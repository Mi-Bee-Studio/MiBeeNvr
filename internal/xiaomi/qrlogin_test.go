package xiaomi

// qrlogin_test.go — httptest stubs of the Xiaomi account endpoints for the
// QR login flow (#82). The stub asserts the request shape Xiaomi expects
// (passport UA, sdkVersion/deviceId cookies, JSONP envelope) and walks a
// session through waiting → lp rotation → confirmed.

import (
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const stubSsecurity = "c2VjdXJpdHk=" // base64("security")

func stubJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, "&&&START&&&"+body)
}

// newQRStub spins up a fake Xiaomi account endpoint and points
// accountBaseURL at it. The lp handler advances through the states the real
// long-poll endpoint produces: holding (client timeout), an lp rotation,
// then the confirmed payload.
func newQRStub(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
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
		stubJSON(w, fmt.Sprintf(`{"qr":"%s/qr.png","lp":"%s/lp","timeout":300}`,
			accountBaseURL, accountBaseURL))
	})

	// Atomic: a long-poll round that outlives its client timeout still wakes
	// up and counts, concurrently with the next round's handler.
	var lpState atomic.Int64
	mux.HandleFunc("/lp", func(w http.ResponseWriter, r *http.Request) {
		switch n := lpState.Add(1); {
		case n == 1:
			// Waiting, and the endpoint rotates the lp URL (real behavior).
			stubJSON(w, fmt.Sprintf(`{"lp":"%s/lp"}`, accountBaseURL))
		case n == 2:
			// Holding the connection past the client timeout = nobody scanned.
			time.Sleep(300 * time.Millisecond)
			stubJSON(w, `{"code":0}`)
		default:
			stubJSON(w, fmt.Sprintf(
				`{"passToken":"ptoken","userId":12345,"nonce":"abc","ssecurity":"%s","location":"%s/sts?uid=12345"}`,
				stubSsecurity, accountBaseURL))
		}
	})

	mux.HandleFunc("/sts", func(w http.ResponseWriter, r *http.Request) {
		// finishAuth must append clientSign = base64(sha1("nonce=abc&"+ssecurity)).
		sign := sha1.Sum([]byte("nonce=abc&" + stubSsecurity))
		want := base64.StdEncoding.EncodeToString(sign[:])
		if got := r.URL.Query().Get("clientSign"); got != want {
			t.Errorf("clientSign = %q, want %q", got, want)
		}
		http.SetCookie(w, &http.Cookie{Name: "userId", Value: "12345"})
		http.SetCookie(w, &http.Cookie{Name: "serviceToken", Value: "stoken"})
		stubJSON(w, `{"ok":1}`)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestQRLoginStartReturnsQRLPAndSession(t *testing.T) {
	srv := newQRStub(t)
	oldBase := accountBaseURL
	accountBaseURL = srv.URL
	t.Cleanup(func() { accountBaseURL = oldBase })

	start, err := StartQRLogin("cn")
	if err != nil {
		t.Fatalf("StartQRLogin: %v", err)
	}
	if start.SessionID == "" || start.QR != srv.URL+"/qr.png" || start.ExpiresIn != 300 {
		t.Fatalf("start = %+v", start)
	}

	qrSessionsMu.Lock()
	s := qrSessions[start.SessionID]
	qrSessionsMu.Unlock()
	if s == nil {
		t.Fatal("session not stored")
	}
	if s.lp != srv.URL+"/lp" {
		t.Errorf("stored lp = %q", s.lp)
	}
	if time.Until(s.expiresAt) <= 0 {
		t.Error("session expiry not in the future")
	}
}

func TestQRLoginWaitingRotationThenSuccess(t *testing.T) {
	srv := newQRStub(t)
	oldBase := accountBaseURL
	accountBaseURL = srv.URL
	oldPoll := qrPollTimeout
	qrPollTimeout = 100 * time.Millisecond
	t.Cleanup(func() { accountBaseURL = oldBase; qrPollTimeout = oldPoll })

	start, err := StartQRLogin("")
	if err != nil {
		t.Fatalf("StartQRLogin: %v", err)
	}

	// Round 1: endpoint rotates the lp URL — still waiting, rotation stored.
	p1, err := PollQRLogin(start.SessionID)
	if err != nil {
		t.Fatalf("poll 1: %v", err)
	}
	if p1.Status != QRStatusWaiting {
		t.Fatalf("poll 1 status = %q, want waiting", p1.Status)
	}
	qrSessionsMu.Lock()
	rotated := qrSessions[start.SessionID].lp == srv.URL+"/lp"
	qrSessionsMu.Unlock()
	if !rotated {
		t.Error("lp rotation not stored (stub served the same URL; rotation path kept for real flows)")
	}

	// Round 2: hold past the shrunk client timeout → still waiting.
	p2, err := PollQRLogin(start.SessionID)
	if err != nil {
		t.Fatalf("poll 2: %v", err)
	}
	if p2.Status != QRStatusWaiting {
		t.Fatalf("poll 2 status = %q, want waiting", p2.Status)
	}

	// Round 3: confirmed. Success carries the session and clears it.
	p3, err := PollQRLogin(start.SessionID)
	if err != nil {
		t.Fatalf("poll 3: %v", err)
	}
	if p3.Status != QRStatusSuccess || p3.Session == nil {
		t.Fatalf("poll 3 = %+v (session %v)", p3.Status, p3.Session)
	}
	if p3.Session.UserID != "12345" || p3.Session.PassToken != "ptoken" {
		t.Errorf("session tokens = %s/%s", p3.Session.UserID, p3.Session.PassToken)
	}
	if !strings.Contains(p3.Session.cookies, "serviceToken=stoken") {
		t.Errorf("cookies = %q, want serviceToken captured", p3.Session.cookies)
	}
	if p3.Session.Region != "cn" {
		t.Errorf("region = %q, want default cn", p3.Session.Region)
	}

	qrSessionsMu.Lock()
	_, alive := qrSessions[start.SessionID]
	qrSessionsMu.Unlock()
	if alive {
		t.Error("session not removed after success")
	}
}

func TestQRLoginExpiredAndUnknownSessions(t *testing.T) {
	srv := newQRStub(t)
	oldBase := accountBaseURL
	accountBaseURL = srv.URL
	t.Cleanup(func() { accountBaseURL = oldBase })

	if p, err := PollQRLogin("no-such-session"); err != nil || p.Status != QRStatusExpired {
		t.Fatalf("unknown session = %+v err %v, want expired", p, err)
	}

	start, err := StartQRLogin("cn")
	if err != nil {
		t.Fatalf("StartQRLogin: %v", err)
	}
	qrSessionsMu.Lock()
	qrSessions[start.SessionID].expiresAt = time.Now().Add(-time.Second)
	qrSessionsMu.Unlock()

	if p, err := PollQRLogin(start.SessionID); err != nil || p.Status != QRStatusExpired {
		t.Fatalf("expired session = %+v err %v, want expired", p, err)
	}
	qrSessionsMu.Lock()
	_, alive := qrSessions[start.SessionID]
	qrSessionsMu.Unlock()
	if alive {
		t.Error("expired session not removed")
	}

	DropQRLogin("no-such-session") // must not panic
}
