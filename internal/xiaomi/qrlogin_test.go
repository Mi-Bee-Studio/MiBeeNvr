package xiaomi

// qrlogin_test.go — an httptest stub of the Xiaomi account endpoints for the
// QR login flow (#82). The stub asserts the request shape Xiaomi expects
// (passport UA, sdkVersion/deviceId cookies, JSONP envelope) and scripts the
// lp holds: a parked hold stands for "nobody scanned yet" and is released by
// the test, an immediate answer stands for a rotation / refusal / code.
// Synchronization is by channels only — no sleeps to get racy.

import (
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const stubSsecurity = "c2VjdXJpdHk=" // base64("security")

func stubJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, "&&&START&&&"+body)
}

// qrStub is a fake Xiaomi account endpoint with scriptable lp holds.
type qrStub struct {
	*httptest.Server

	mu      sync.Mutex
	script  []string // bodies of successive holds; "" = park, "403" = refuse, "raw:…" = unprefixed
	lpCalls int
	ua      string
	cookie  string

	parked   chan struct{} // a hold arrived and is parked
	released chan string   // the body that releases a parked hold
	gone     chan struct{} // a parked hold's client went away
}

func newQRStub(t *testing.T, script ...string) *qrStub {
	t.Helper()
	q := &qrStub{
		script:   append([]string(nil), script...),
		parked:   make(chan struct{}, 8),
		released: make(chan string, 8),
		gone:     make(chan struct{}, 8),
	}
	mux := http.NewServeMux()
	// QR image route: QRLoginImage fetches this for a live session. Served as
	// a real PNG so the proxy path is exercised end to end against the stub.
	mux.HandleFunc("/qr.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A})
	})
	mux.HandleFunc("/longPolling/loginUrl", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); !strings.HasPrefix(got, "APP/com.xiaomi.mihome") {
			t.Errorf("loginUrl UA = %q, want Mi Home passport UA", got)
		}
		if c := r.Header.Get("Cookie"); !strings.Contains(c, "sdkVersion=accountsdk-18.8.15") || !strings.Contains(c, "deviceId=") {
			t.Errorf("loginUrl cookies = %q, want sdkVersion+deviceId", c)
		}
		if r.URL.Query().Get("sid") != "xiaomiio" {
			t.Errorf("loginUrl sid = %q", r.URL.Query().Get("sid"))
		}
		stubJSON(w, fmt.Sprintf(`{"qr":"%s/qr.png","lp":"%s/lp","timeout":300}`, accountBaseURL, accountBaseURL))
	})
	mux.HandleFunc("/lp", func(w http.ResponseWriter, r *http.Request) {
		q.mu.Lock()
		q.lpCalls++
		q.ua = r.Header.Get("User-Agent")
		q.cookie = r.Header.Get("Cookie")
		var step string
		if len(q.script) > 0 {
			step, q.script = q.script[0], q.script[1:]
		}
		q.mu.Unlock()

		if step == "" {
			q.parked <- struct{}{}
			select {
			case body := <-q.released:
				stubJSON(w, body)
			case <-r.Context().Done():
				q.gone <- struct{}{}
			}
			return
		}
		if step == "403" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if strings.HasPrefix(step, "raw:") {
			fmt.Fprint(w, strings.TrimPrefix(step, "raw:"))
			return
		}
		stubJSON(w, step)
	})
	mux.HandleFunc("/sts", func(w http.ResponseWriter, r *http.Request) {
		sign := sha1.Sum([]byte("nonce=1234567890&" + stubSsecurity))
		want := base64.StdEncoding.EncodeToString(sign[:])
		if got := r.URL.Query().Get("clientSign"); got != want {
			t.Errorf("clientSign = %q, want %q", got, want)
		}
		http.SetCookie(w, &http.Cookie{Name: "userId", Value: "12345"})
		http.SetCookie(w, &http.Cookie{Name: "serviceToken", Value: "stoken"})
		stubJSON(w, `{"ok":1}`)
	})

	q.Server = httptest.NewServer(mux)
	t.Cleanup(q.Close)
	return q
}

// use points the package at the stub for the test's duration.
func (q *qrStub) use(t *testing.T) {
	t.Helper()
	old := accountBaseURL
	accountBaseURL = q.URL
	t.Cleanup(func() { accountBaseURL = old })
}

func await(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func awaitDone(t *testing.T, s *qrSession) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the hold goroutine to finish")
	}
}

func sessionOf(t *testing.T, id string) *qrSession {
	t.Helper()
	qrSessionsMu.Lock()
	defer qrSessionsMu.Unlock()
	s := qrSessions[id]
	if s == nil {
		t.Fatal("session not stored")
	}
	return s
}

const confirmedBody = `{"code":0,"passToken":"ptoken","userId":12345,"nonce":1234567890,"ssecurity":"` + stubSsecurity + `","location":"%s/sts?uid=12345"}`

func TestQRLoginStartShowsQRAndParksOneHold(t *testing.T) {
	q := newQRStub(t)
	q.use(t)

	start, err := StartQRLogin("cn")
	if err != nil {
		t.Fatalf("StartQRLogin: %v", err)
	}
	if start.SessionID == "" || start.QR != q.URL+"/qr.png" || start.ExpiresIn != 300 {
		t.Fatalf("start = %+v", start)
	}
	await(t, "the lp hold", q.parked)

	q.mu.Lock()
	ua, cookie, calls := q.ua, q.cookie, q.lpCalls
	q.mu.Unlock()
	if !strings.HasPrefix(ua, "APP/com.xiaomi.mihome") || !strings.Contains(cookie, "sdkVersion=accountsdk-18.8.15") {
		t.Errorf("hold headers ua=%q cookie=%q", ua, cookie)
	}

	// A status read answers at once and never touches lp.
	for i := range 3 {
		began := time.Now()
		p, err := PollQRLogin(start.SessionID)
		if err != nil || p.Status != QRStatusWaiting {
			t.Fatalf("poll %d = %+v err %v, want waiting", i, p, err)
		}
		if time.Since(began) > time.Second {
			t.Fatalf("poll %d blocked for %s — it must not wait on the hold", i, time.Since(began))
		}
	}
	q.mu.Lock()
	callsAfter := q.lpCalls
	q.mu.Unlock()
	if callsAfter != calls || calls != 1 {
		t.Errorf("lp holds = %d then %d, want exactly one", calls, callsAfter)
	}

	DropQRLogin(start.SessionID)
	await(t, "the parked hold to be released by the drop", q.gone)
}

func TestQRLoginHoldConfirmsOnScan(t *testing.T) {
	q := newQRStub(t)
	q.use(t)

	start, err := StartQRLogin("")
	if err != nil {
		t.Fatalf("StartQRLogin: %v", err)
	}
	await(t, "the lp hold", q.parked)
	if p, _ := PollQRLogin(start.SessionID); p.Status != QRStatusWaiting {
		t.Fatalf("before the scan = %q, want waiting", p.Status)
	}

	q.released <- fmt.Sprintf(confirmedBody, q.URL)
	awaitDone(t, sessionOf(t, start.SessionID))

	p, err := PollQRLogin(start.SessionID)
	if err != nil {
		t.Fatalf("poll after the scan: %v", err)
	}
	if p.Status != QRStatusSuccess || p.Session == nil {
		t.Fatalf("poll after the scan = %+v", p.Status)
	}
	if p.Session.UserID != "12345" || p.Session.PassToken != "ptoken" || p.Session.Region != "cn" {
		t.Errorf("session = %s/%s/%s", p.Session.UserID, p.Session.PassToken, p.Session.Region)
	}
	if !strings.Contains(p.Session.cookies, "serviceToken=stoken") {
		t.Errorf("cookies = %q, want serviceToken captured", p.Session.cookies)
	}

	// Success is reported once; the session is retired with it.
	qrSessionsMu.Lock()
	_, alive := qrSessions[start.SessionID]
	qrSessionsMu.Unlock()
	if alive {
		t.Error("session not retired after success was reported")
	}
	if p, _ := PollQRLogin(start.SessionID); p.Status != QRStatusExpired {
		t.Errorf("poll after success = %q, want expired", p.Status)
	}
}

func TestQRLoginScanSeenThenConfirmed(t *testing.T) {
	q := newQRStub(t)
	q.use(t)
	// The first hold is answered at once — no result, a rotated lp; the
	// follow-up hold parks.
	q.push(fmt.Sprintf(`{"code":0,"lp":"%s/lp"}`, q.URL))

	start, err := StartQRLogin("cn")
	if err != nil {
		t.Fatalf("StartQRLogin: %v", err)
	}
	// The first hold is answered at once (no result, rotated lp); the
	// follow-up hold parks.
	await(t, "the follow-up lp hold", q.parked)
	if p, _ := PollQRLogin(start.SessionID); p.Status != QRStatusScanned {
		t.Fatalf("after the rotation = %q, want scanned", p.Status)
	}

	q.released <- fmt.Sprintf(confirmedBody, q.URL)
	awaitDone(t, sessionOf(t, start.SessionID))
	if p, _ := PollQRLogin(start.SessionID); p.Status != QRStatusSuccess {
		t.Fatalf("after the scan = %q, want success", p.Status)
	}
}

func TestQRLoginTerminalAnswersAreExpired(t *testing.T) {
	cases := map[string]string{
		"refused 403":   "403",
		"non-zero code": `{"code":20033,"desc":"expired"}`,
		"no prefix":     "raw:{\"code\":0}",
	}
	for name, step := range cases {
		t.Run(name, func(t *testing.T) {
			q := newQRStub(t, step)
			q.use(t)
			start, err := StartQRLogin("cn")
			if err != nil {
				t.Fatalf("StartQRLogin: %v", err)
			}
			awaitDone(t, sessionOf(t, start.SessionID))
			p, err := PollQRLogin(start.SessionID)
			if err != nil || p.Status != QRStatusExpired {
				t.Fatalf("poll = %+v err %v, want expired", p.Status, err)
			}
		})
	}
}

func TestQRLoginDropReleasesTheHold(t *testing.T) {
	q := newQRStub(t)
	q.use(t)

	start, err := StartQRLogin("cn")
	if err != nil {
		t.Fatalf("StartQRLogin: %v", err)
	}
	await(t, "the lp hold", q.parked)
	DropQRLogin(start.SessionID)
	await(t, "the client to go away", q.gone)
	if p, _ := PollQRLogin(start.SessionID); p.Status != QRStatusExpired {
		t.Fatalf("poll after drop = %q, want expired", p.Status)
	}
}

func TestQRLoginLifetimePassedReadsAsExpired(t *testing.T) {
	qrSessionsMu.Lock()
	qrSessions["old"] = &qrSession{
		expiresAt: time.Now().Add(-time.Second),
		done:      make(chan struct{}),
		cancel:    func() {},
	}
	qrSessionsMu.Unlock()
	if p, err := PollQRLogin("old"); err != nil || p.Status != QRStatusExpired {
		t.Fatalf("poll past the lifetime = %+v err %v, want expired", p.Status, err)
	}
	DropQRLogin("old")
}

func TestQRLoginHoldEndsByDeadlineWhenXiaomiNeverAnswers(t *testing.T) {
	oldGrace, oldLifetime := qrHoldGrace, qrSessionLifetime
	qrHoldGrace = 100 * time.Millisecond
	qrSessionLifetime = func(int) time.Duration { return 200 * time.Millisecond }
	t.Cleanup(func() { qrHoldGrace, qrSessionLifetime = oldGrace, oldLifetime })

	q := newQRStub(t)
	q.use(t)
	start, err := StartQRLogin("cn")
	if err != nil {
		t.Fatalf("StartQRLogin: %v", err)
	}
	await(t, "the lp hold", q.parked)

	// Nobody scans and Xiaomi stays silent: the hold is bounded by the
	// lifetime plus the grace, ends on its own and reports expired.
	awaitDone(t, sessionOf(t, start.SessionID))
	await(t, "the abandoned hold's client to go away", q.gone)
	if p, err := PollQRLogin(start.SessionID); err != nil || p.Status != QRStatusExpired {
		t.Fatalf("poll = %+v err %v, want expired", p.Status, err)
	}
}

func TestQRLoginUnknownAndStaleSessions(t *testing.T) {
	if p, err := PollQRLogin("no-such-session"); err != nil || p.Status != QRStatusExpired {
		t.Fatalf("unknown session = %+v err %v, want expired", p.Status, err)
	}
	DropQRLogin("no-such-session") // must not panic

	qrSessionsMu.Lock()
	qrSessions["stale"] = &qrSession{
		expiresAt: time.Now().Add(-time.Hour),
		done:      make(chan struct{}),
		cancel:    func() {},
	}
	qrSessionsMu.Unlock()

	q := newQRStub(t)
	q.use(t)
	start, err := StartQRLogin("cn")
	if err != nil {
		t.Fatalf("StartQRLogin: %v", err)
	}
	qrSessionsMu.Lock()
	_, stale := qrSessions["stale"]
	qrSessionsMu.Unlock()
	if stale {
		t.Error("stale session not swept by StartQRLogin")
	}
	DropQRLogin(start.SessionID)
}

// push queues an immediate answer for the next lp hold ("" parks it).
func (q *qrStub) push(step string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.script = append(q.script, step)
}

// QRLoginImage streams the session's QR image from the stub: a live session
// gets the PNG bytes, an unknown id reports ErrQRSessionUnknown. This is the
// fetch half of the /api/xiaomi/qr/image proxy (the SPA CSP pins img-src to
// same-origin, so the image URL can never be handed to the browser).
func TestQRLoginImageFetchesLiveSessionQR(t *testing.T) {
	q := newQRStub(t, "")
	q.use(t)
	start, err := StartQRLogin("cn")
	if err != nil {
		t.Fatalf("StartQRLogin: %v", err)
	}
	defer DropQRLogin(start.SessionID)

	img, err := QRLoginImage(start.SessionID)
	if err != nil {
		t.Fatalf("QRLoginImage: %v", err)
	}
	if len(img) == 0 {
		t.Fatal("QRLoginImage returned empty image")
	}

	if _, err := QRLoginImage("nosuchsession"); !errors.Is(err, ErrQRSessionUnknown) {
		t.Fatalf("unknown session err = %v, want ErrQRSessionUnknown", err)
	}
}
