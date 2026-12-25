// SPDX-License-Identifier: MIT

package xiaomi

// qrlogin.go — Xiaomi QR-code login: the user scans with the Mi Home app
// (#82), no account password flows through the NVR.
//
// Flow: start a login session at account.xiaomi.com/longPolling/loginUrl and
// show the returned `qr` image URL. The session's `lp` URL is then held in
// ONE un-interrupted request that Xiaomi answers only once the scan is
// confirmed or the QR expires. The hold runs in a goroutine owned by the
// session; PollQRLogin only reads its outcome. The hold is never cut and
// re-issued — aborting it makes Xiaomi invalidate the ticket before its
// nominal lifetime — so it is bounded by nothing but the session lifetime.
// The lp URL, which alone can yield the passToken after confirmation, never
// leaves this package; callers only see a random session id.

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/slogx"
)

// ErrQRSessionUnknown reports a session id that no longer maps to a live QR
// login (never existed, cancelled, expired, or swept). The API maps it to 404.
var ErrQRSessionUnknown = errors.New("xiaomi: qr login: unknown or expired session")

// qrLogger carries the session timeline (opened / scan seen / terminal state
// with the failing branch) — every failure below collapses to "expired" for
// the UI, so without this log a real-device scan failure is undiagnosable.
// Never log tickets, passTokens, cookies, or the Xiaomi userId here.
var qrLogger = slogx.Component("xiaomi-qr")

// accountBaseURL is overridable in tests (httptest stubs the Xiaomi side).
var accountBaseURL = "https://account.xiaomi.com"

// miHomeUA mimics the Mi Home app's passport UA — Xiaomi's loginUrl endpoint
// rejects browser UAs (reference: xiaomi-home-mcp login.py).
const miHomeUA = "APP/com.xiaomi.mihome APPV/6.0.103 iosPassportSDK/3.9.0 iOS/14.4 miHSTS"

// qrHoldGrace is how long past the nominal expiry the hold may run before
// the session is declared expired by deadline. A var so tests can shrink it.
var qrHoldGrace = 15 * time.Second

// qrSessionLifetime maps Xiaomi's reported timeout to the session lifetime:
// values over 10000 are milliseconds (older endpoints vary), a missing one
// falls back to five minutes. A var so tests can shrink it.
var qrSessionLifetime = func(reported int) time.Duration {
	if reported <= 0 || reported > 10000 {
		return 300 * time.Second
	}
	return time.Duration(reported) * time.Second
}

const (
	// qrRetireAfter is how long a finished session stays reportable before
	// the next StartQRLogin sweeps it.
	qrRetireAfter = 2 * time.Minute
	// qrReholdPause and qrReholdLimit bound the continuation loop for the
	// case where Xiaomi answers a hold without a result.
	qrReholdPause = 500 * time.Millisecond
	qrReholdLimit = 20
)

// qrSession holds one pending QR login. lp and qr are server-only.
type qrSession struct {
	// Immutable after construction.
	id      string // random session id — safe to log, no credential material
	lp      string
	qr      string // QR image URL on account.xiaomi.com; fetched on demand for the API image proxy
	ua      string
	cookies string
	region  string
	client  *http.Client // bounded client for the service-token exchange

	// Lifecycle.
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{} // closed once the hold goroutine has finished

	// State, guarded by mu. expiresAt is written once, at construction.
	mu        sync.Mutex
	expiresAt time.Time
	scanned   bool
	status    string        // "" until the hold finished
	session   *CloudSession // set on success
	err       error         // set when the finish is a failure the caller must see
}

var (
	qrSessionsMu sync.Mutex
	qrSessions   = make(map[string]*qrSession)
)

// QRLoginStart is the payload for a freshly started QR login.
type QRLoginStart struct {
	SessionID string `json:"session_id"`
	QR        string `json:"qr"`
	ExpiresIn int    `json:"expires_in"`
}

// QR login statuses as PollQRLogin reports them.
const (
	QRStatusWaiting = "waiting"
	QRStatusScanned = "scanned" // scan seen, confirmation on the phone still pending
	QRStatusExpired = "expired"
	QRStatusSuccess = "success"
)

// QRLoginPoll is one status read. Session is set only on success.
type QRLoginPoll struct {
	Status  string
	Session *CloudSession
}

// StartQRLogin opens a QR login session and returns the QR image URL for the
// frontend plus a server-side session id for status reads. region picks the
// locale sent to Xiaomi (cn → zh_CN, otherwise en_US).
func StartQRLogin(region string) (*QRLoginStart, error) {
	if region == "" {
		region = "cn"
	}
	locale := "en_US"
	if region == "cn" {
		locale = "zh_CN"
	}
	deviceID := randString(16)

	params := url.Values{
		"_qrsize":      {"480"},
		"qs":           {"%3Fsid%3Dxiaomiio%26_json%3Dtrue"},
		"callback":     {"https://sts.api.io.mi.com/sts"},
		"_hasLogo":     {"false"},
		"sid":          {"xiaomiio"},
		"serviceParam": {""},
		"_locale":      {locale},
		"_dc":          {strconv.FormatInt(time.Now().UnixMilli(), 10)},
	}
	req, err := http.NewRequest(http.MethodGet, accountBaseURL+"/longPolling/loginUrl?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", miHomeUA)
	req.Header.Set("Cookie", "sdkVersion=accountsdk-18.8.15; deviceId="+deviceID)

	client := &http.Client{Timeout: 15 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("xiaomi: qr login start: %w", err)
	}

	var v struct {
		QR      string `json:"qr"`
		LP      string `json:"lp"`
		Timeout int    `json:"timeout"`
	}
	if _, err = readLoginResponse(res.Body, &v); err != nil {
		return nil, err
	}
	if v.QR == "" || v.LP == "" {
		return nil, fmt.Errorf("xiaomi: qr login: response lacks qr/lp")
	}

	lifetime := qrSessionLifetime(v.Timeout)

	id := randString(16)
	ctx, cancel := context.WithCancel(context.Background())
	s := &qrSession{
		id:        id,
		lp:        v.LP,
		ua:        miHomeUA,
		cookies:   "sdkVersion=accountsdk-18.8.15; deviceId=" + deviceID,
		region:    region,
		client:    client,
		expiresAt: time.Now().Add(lifetime),
		ctx:       ctx,
		cancel:    cancel,
		done:      make(chan struct{}),
		qr:        v.QR,
	}

	qrSessionsMu.Lock()
	sweepQRSessionsLocked(time.Now())
	qrSessions[id] = s
	qrSessionsMu.Unlock()

	go s.hold()

	qrLogger.Info("qr login session opened", "session_id", id, "lifetime_s", int(lifetime/time.Second), "region", region)
	return &QRLoginStart{SessionID: id, QR: v.QR, ExpiresIn: int(lifetime / time.Second)}, nil
}

// PollQRLogin reports the session's status without talking to Xiaomi:
// waiting / scanned while the hold is running, expired once it is over or
// the nominal lifetime has passed, success with the authenticated
// CloudSession (reported once — the session is retired with it).
func PollQRLogin(sessionID string) (*QRLoginPoll, error) {
	qrSessionsMu.Lock()
	s := qrSessions[sessionID]
	if s != nil && s.expiredBefore(time.Now().Add(-qrRetireAfter)) {
		delete(qrSessions, sessionID)
		s = nil
	}
	qrSessionsMu.Unlock()
	if s == nil {
		return &QRLoginPoll{Status: QRStatusExpired}, nil
	}

	s.mu.Lock()
	status, scanned, session, err := s.status, s.scanned, s.session, s.err
	pastLifetime := time.Now().After(s.expiresAt)
	s.mu.Unlock()

	switch {
	case status == QRStatusSuccess:
		qrSessionsMu.Lock()
		delete(qrSessions, sessionID)
		qrSessionsMu.Unlock()
		return &QRLoginPoll{Status: QRStatusSuccess, Session: session}, nil
	case status != "":
		if err != nil {
			return nil, err
		}
		return &QRLoginPoll{Status: status}, nil
	case pastLifetime:
		return &QRLoginPoll{Status: QRStatusExpired}, nil
	case scanned:
		return &QRLoginPoll{Status: QRStatusScanned}, nil
	}
	return &QRLoginPoll{Status: QRStatusWaiting}, nil
}

// expiredBefore reports whether the session's nominal lifetime had already
// passed at t. Safe under qrSessionsMu (lock order qrSessionsMu → mu).
func (s *qrSession) expiredBefore(t time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.expiresAt.Before(t)
}

// qrImageMaxBytes bounds the proxied QR image (Xiaomi serves a ~15KB PNG at
// 480px; anything larger is rejected rather than buffered).
const qrImageMaxBytes = 1 << 20

// QRLoginImage fetches the QR code image for a live session from Xiaomi and
// returns the PNG bytes. The image URL never left the server — the SPA's CSP
// pins img-src to same-origin, so the browser cannot load account.xiaomi.com
// directly and the UI proxies through here. The query carries only the random
// session id; the URL is resolved server-side, leaving no redirect surface.
func QRLoginImage(sessionID string) ([]byte, error) {
	qrSessionsMu.Lock()
	s := qrSessions[sessionID]
	if s != nil && s.expiredBefore(time.Now()) {
		delete(qrSessions, sessionID)
		s = nil
	}
	qrSessionsMu.Unlock()
	if s == nil {
		return nil, ErrQRSessionUnknown
	}
	if s.qr == "" {
		return nil, ErrQRSessionUnknown
	}

	req, err := http.NewRequest(http.MethodGet, s.qr, nil)
	if err != nil {
		return nil, fmt.Errorf("xiaomi: qr image request: %w", err)
	}
	req.Header.Set("User-Agent", miHomeUA)
	client := &http.Client{Timeout: 10 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("xiaomi: qr image fetch: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("xiaomi: qr image fetch: status %d", res.StatusCode)
	}
	img, err := io.ReadAll(io.LimitReader(res.Body, qrImageMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("xiaomi: qr image read: %w", err)
	}
	if len(img) > qrImageMaxBytes {
		return nil, fmt.Errorf("xiaomi: qr image exceeds %d bytes", qrImageMaxBytes)
	}
	return img, nil
}

// deadline is the latest the hold may run: the nominal lifetime plus the grace.
func (s *qrSession) deadline() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.expiresAt.Add(qrHoldGrace)
}

// DropQRLogin removes a pending session (user cancelled the scan) and
// releases its hold.
func DropQRLogin(sessionID string) {
	qrSessionsMu.Lock()
	s := qrSessions[sessionID]
	delete(qrSessions, sessionID)
	qrSessionsMu.Unlock()
	if s != nil {
		s.cancel()
	}
}

// sweepQRSessionsLocked retires sessions that finished long enough ago that
// every caller has had the chance to read the outcome. Caller holds
// qrSessionsMu.
func sweepQRSessionsLocked(now time.Time) {
	for id, s := range qrSessions {
		if s.expiredBefore(now.Add(-qrRetireAfter)) {
			s.cancel()
			delete(qrSessions, id)
		}
	}
}

// qrHoldPayload is Xiaomi's answer to the lp hold. Every field stays
// json.RawMessage: the shapes drift across passport flows — the real-device
// confirmations of 2026-12-20 carried the nonce as a JSON NUMBER, and a
// typed string field failed to unmarshal the whole answer, ending every
// real scan as "expired" while the phone happily reported success. The
// envelope must decode no matter what types Xiaomi picked; accessors then
// render the wire bytes verbatim where a signature needs them.
type qrHoldPayload struct {
	Code      json.RawMessage `json:"code"`
	PassToken json.RawMessage `json:"passToken"`
	UserID    json.RawMessage `json:"userId"`
	Nonce     json.RawMessage `json:"nonce"`
	Security  json.RawMessage `json:"ssecurity"`
	Location  json.RawMessage `json:"location"`
	LP        json.RawMessage `json:"lp"`
}

// rawText renders a JSON scalar as the literal text Xiaomi put on the wire:
// quoted strings lose their quotes, numbers keep every digit verbatim —
// a float64 round-trip would mangle large nonces and break the clientSign
// signature. Absent fields read as the empty string.
func rawText(raw json.RawMessage) string {
	t := strings.TrimSpace(string(raw))
	if len(t) >= 2 && t[0] == '"' && t[len(t)-1] == '"' {
		var s string
		if json.Unmarshal([]byte(t), &s) == nil {
			return s
		}
	}
	return t
}

// rawInt reads a JSON number (or numeric string) as an int, 0 when absent
// or unparsable — code 0 is the "no error" value, so absent ≙ 0.
func rawInt(raw json.RawMessage) int {
	n, _ := strconv.Atoi(rawText(raw))
	return n
}

// hold keeps one request open on the lp URL until Xiaomi answers, following
// an lp rotation when one is handed over. It ends in exactly one finish:
// success with the authenticated session, expired, or expired carrying the
// error of a failed service-token exchange.
func (s *qrSession) hold() {
	defer close(s.done)
	client := &http.Client{} // no Timeout: only Xiaomi answering or ctx bounds the hold
	deadline := s.deadline()
	lp := s.lp
	reholds := 0

	for {
		hctx, cancel := context.WithDeadline(s.ctx, deadline)
		req, err := http.NewRequestWithContext(hctx, http.MethodGet, lp, nil)
		if err != nil {
			cancel()
			s.finishExpired("request_build_failed", nil)
			return
		}
		req.Header.Set("User-Agent", s.ua)
		req.Header.Set("Cookie", s.cookies)

		res, err := client.Do(req)
		if err != nil {
			// Dropped (user cancel), or past the session's deadline.
			cancel()
			if s.ctx.Err() == context.Canceled {
				s.finishExpired("cancelled", nil)
			} else {
				s.finishExpired("deadline_reached", nil)
			}
			return
		}
		var v qrHoldPayload
		_, perr := readLoginResponse(res.Body, &v)
		cancel()
		// Xiaomi's own page treats anything but a code-0 answer as the end of
		// the QR: refused (403), a non-zero code, or an unreadable body.
		if res.StatusCode != http.StatusOK || perr != nil || rawInt(v.Code) != 0 {
			switch {
			case res.StatusCode != http.StatusOK:
				s.finishExpired("lp_answer_status", fmt.Errorf("http %d", res.StatusCode))
			case perr != nil:
				s.finishExpired("lp_answer_unreadable", perr)
			default:
				s.finishExpired("lp_answer_code", fmt.Errorf("code %d", rawInt(v.Code)))
			}
			return
		}
		if rawText(v.PassToken) != "" {
			session, err := confirmQRLogin(s, v)
			if err != nil {
				// Shipped semantics: the confirm error travels to the poll
				// caller (502) so the raw reason reaches the operator, while
				// every other branch reads as plain expired in the UI.
				qrLogger.Warn("qr login session expired", "session_id", s.id, "reason", "confirm_failed", "detail", err.Error())
				s.finish(QRStatusExpired, nil, err)
				return
			}
			qrLogger.Info("qr login confirmed", "session_id", s.id)
			s.finish(QRStatusSuccess, session, nil)
			return
		}

		// Answered without a result: the scan was seen and the confirmation
		// on the phone is still pending. Keep holding — on the rotated URL
		// when one is given — bounded so a chatty endpoint cannot spin.
		s.mu.Lock()
		first := !s.scanned
		s.scanned = true
		s.mu.Unlock()
		if first {
			qrLogger.Info("qr scan seen, waiting for phone confirmation", "session_id", s.id)
		}
		reholds++
		if reholds > qrReholdLimit {
			s.finishExpired("rehold_limit", nil)
			return
		}
		if lpNext := rawText(v.LP); lpNext != "" {
			lp = lpNext
		}
		select {
		case <-s.ctx.Done():
			s.finishExpired("cancelled", nil)
			return
		case <-time.After(qrReholdPause):
		}
	}
}

// finishExpired records the terminal expired state and logs WHICH branch
// ended the session — the UI shows plain "expired" for every failure, so
// this tag is the only diagnostic surface for a real-device scan. The err
// argument is log-only detail: the session always finishes as a plain
// expired status so the UI keeps its regenerate flow (the shipped contract;
// only confirm_failed carries its error to the caller).
func (s *qrSession) finishExpired(reason string, err error) {
	if err != nil {
		qrLogger.Warn("qr login session expired", "session_id", s.id, "reason", reason, "detail", err.Error())
	} else {
		qrLogger.Info("qr login session expired", "session_id", s.id, "reason", reason)
	}
	s.finish(QRStatusExpired, nil, nil)
}

func (s *qrSession) finish(status string, session *CloudSession, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.session, s.err = status, session, err
}

// confirmQRLogin completes a confirmed scan: the clientSign location
// exchange that yields the xiaomiio service token.
func confirmQRLogin(s *qrSession, v qrHoldPayload) (*CloudSession, error) {
	userID := strings.TrimSpace(rawText(v.UserID))
	security := rawText(v.Security)
	location0 := rawText(v.Location)
	if userID == "" || location0 == "" || security == "" {
		// Field presence only — the raw payload carries the passToken, and
		// this error string reaches the UI toast and the log verbatim.
		return nil, fmt.Errorf("xiaomi: qr login confirmation incomplete (userId=%t location=%t ssecurity=%t)", userID != "", location0 != "", security != "")
	}

	// The signature covers the nonce EXACTLY as Xiaomi wrote it on the wire
	// (rawText keeps numeric nonces verbatim — a float round-trip would add
	// an exponent and the sha1 would never match).
	nsec := "nonce=" + rawText(v.Nonce) + "&" + security
	sign := sha1.Sum([]byte(nsec))
	clientSign := base64.StdEncoding.EncodeToString(sign[:])
	location := location0 + "&clientSign=" + url.QueryEscape(clientSign)

	securityBytes, err := base64.StdEncoding.DecodeString(security)
	if err != nil {
		return nil, fmt.Errorf("xiaomi: qr login ssecurity: %w", err)
	}

	c := &Cloud{
		client:    s.client,
		sid:       "xiaomiio",
		region:    s.region,
		userID:    userID,
		passToken: rawText(v.PassToken),
		ssecurity: securityBytes,
	}
	if err := c.finishAuth(location, true); err != nil {
		return nil, fmt.Errorf("xiaomi: qr login service token: %w", err)
	}
	// finishAuth only walks redirects/cookies; an exchange that ends without
	// the serviceToken cookie is a failed confirmation, not a usable session.
	if !c.hasServiceToken() {
		return nil, errors.New("xiaomi: qr login service token missing after confirmation exchange")
	}

	return &CloudSession{
		UserID:    c.userID,
		PassToken: c.passToken,
		Region:    s.region,
		client:    c.client,
		ssecurity: c.ssecurity,
		cookies:   c.cookies,
	}, nil
}
