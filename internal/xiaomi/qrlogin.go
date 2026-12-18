// SPDX-License-Identifier: MIT

package xiaomi

// qrlogin.go — Xiaomi QR-code login: the user scans with the Mi Home app
// (#82), no account password flows through the NVR.
//
// Flow: start a login session at account.xiaomi.com/longPolling/loginUrl,
// show the returned `qr` image URL, then long-poll the session's `lp` URL
// until the scan is confirmed (passToken present) or the session expires.
// The lp URL — which alone can yield the passToken after confirmation —
// never leaves this package; callers only see a random session id.

import (
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// accountBaseURL is overridable in tests (httptest stubs the Xiaomi side).
var accountBaseURL = "https://account.xiaomi.com"

// miHomeUA mimics the Mi Home app's passport UA — Xiaomi's loginUrl endpoint
// rejects browser UAs (reference: xiaomi-home-mcp login.py).
const miHomeUA = "APP/com.xiaomi.mihome APPV/6.0.103 iosPassportSDK/3.9.0 iOS/14.4 miHSTS"

// qrPollTimeout bounds one lp long-poll; the client is expected to call
// poll again while the result is "waiting". A var so tests can shrink it.
var qrPollTimeout = 12 * time.Second

// qrSession holds one pending QR login. lp is server-only.
type qrSession struct {
	lp        string
	ua        string
	cookies   string
	region    string
	client    *http.Client
	expiresAt time.Time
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

// QR login poll statuses.
const (
	QRStatusWaiting = "waiting"
	QRStatusExpired = "expired"
	QRStatusSuccess = "success"
)

// QRLoginPoll reports one poll round. Session is set only on success.
type QRLoginPoll struct {
	Status  string
	Session *CloudSession
}

// StartQRLogin opens a QR login session and returns the QR image URL for the
// frontend plus a server-side session id for polling. region picks the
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

	// Xiaomi reports the session lifetime in the response; treat values over
	// 10000 as milliseconds (older endpoints vary).
	expires := v.Timeout
	if expires <= 0 || expires > 10000 {
		expires = 300
	}

	id := randString(16)
	qrSessionsMu.Lock()
	qrSessions[id] = &qrSession{
		lp:        v.LP,
		ua:        miHomeUA,
		cookies:   "sdkVersion=accountsdk-18.8.15; deviceId=" + deviceID,
		region:    region,
		client:    client,
		expiresAt: time.Now().Add(time.Duration(expires) * time.Second),
	}
	qrSessionsMu.Unlock()

	return &QRLoginStart{SessionID: id, QR: v.QR, ExpiresIn: expires}, nil
}

// PollQRLogin long-polls one round for sessionID. "waiting" means the scan
// is not confirmed yet and the caller should poll again; "expired" removes
// the session; "success" returns an authenticated CloudSession (and removes
// the session — the login is complete).
func PollQRLogin(sessionID string) (*QRLoginPoll, error) {
	qrSessionsMu.Lock()
	s := qrSessions[sessionID]
	if s != nil && time.Now().After(s.expiresAt) {
		delete(qrSessions, sessionID)
		s = nil
	}
	qrSessionsMu.Unlock()
	if s == nil {
		return &QRLoginPoll{Status: QRStatusExpired}, nil
	}

	req, err := http.NewRequest(http.MethodGet, s.lp, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.ua)
	req.Header.Set("Cookie", s.cookies)

	client := *s.client
	client.Timeout = qrPollTimeout
	res, err := client.Do(req)
	if err == nil {
		var v struct {
			PassToken string `json:"passToken"`
			UserID    any    `json:"userId"`
			Nonce     string `json:"nonce"`
			Security  string `json:"ssecurity"`
			Location  string `json:"location"`
			LP        string `json:"lp"`
		}
		body, perr := readLoginResponse(res.Body, &v)
		if perr == nil {
			// The lp URL can rotate mid-wait; follow it.
			if v.LP != "" && v.LP != s.lp {
				qrSessionsMu.Lock()
				s.lp = v.LP
				qrSessionsMu.Unlock()
			}
			if v.PassToken != "" {
				// Scan confirmed: exchange for a xiaomiio service token like
				// the password flow. A malformed confirmation is a real error.
				return confirmQRLogin(sessionID, s, v, body)
			}
		}
	}
	// Everything else — the endpoint holding the connection while nobody
	// scans (client timeout), transient transport errors, garbage payloads —
	// means "not confirmed yet, poll again".
	return &QRLoginPoll{Status: QRStatusWaiting}, nil
}

// confirmQRLogin completes a confirmed scan: clientSign location exchange,
// session teardown and the authenticated session for the caller.
func confirmQRLogin(sessionID string, s *qrSession, v struct {
	PassToken string `json:"passToken"`
	UserID    any    `json:"userId"`
	Nonce     string `json:"nonce"`
	Security  string `json:"ssecurity"`
	Location  string `json:"location"`
	LP        string `json:"lp"`
}, body []byte,
) (*QRLoginPoll, error) {
	userID := strings.TrimSpace(fmt.Sprintf("%v", v.UserID))
	if userID == "" || v.Location == "" || v.Security == "" {
		return nil, fmt.Errorf("xiaomi: qr login confirmation incomplete: %s", body)
	}

	nsec := "nonce=" + v.Nonce + "&" + v.Security
	sign := sha1.Sum([]byte(nsec))
	clientSign := base64.StdEncoding.EncodeToString(sign[:])
	location := v.Location + "&clientSign=" + url.QueryEscape(clientSign)

	securityBytes, err := base64.StdEncoding.DecodeString(v.Security)
	if err != nil {
		return nil, fmt.Errorf("xiaomi: qr login ssecurity: %w", err)
	}

	c := &Cloud{
		client:    s.client,
		sid:       "xiaomiio",
		region:    s.region,
		userID:    userID,
		passToken: v.PassToken,
		ssecurity: securityBytes,
	}
	if err := c.finishAuth(location); err != nil {
		return nil, fmt.Errorf("xiaomi: qr login service token: %w", err)
	}

	qrSessionsMu.Lock()
	delete(qrSessions, sessionID)
	qrSessionsMu.Unlock()

	return &QRLoginPoll{
		Status: QRStatusSuccess,
		Session: &CloudSession{
			UserID:    c.userID,
			PassToken: c.passToken,
			Region:    s.region,
			client:    c.client,
			ssecurity: c.ssecurity,
			cookies:   c.cookies,
		},
	}, nil
}

// DropQRLogin removes a pending session (user cancelled the scan).
func DropQRLogin(sessionID string) {
	qrSessionsMu.Lock()
	defer qrSessionsMu.Unlock()
	delete(qrSessions, sessionID)
}
