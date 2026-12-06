package onboarding

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The ISAPI hardening against a fake device surface. The digest client
// passes non-401 responses straight through, so the fake needs no auth.

func timeDocXML(offset string, t time.Time) string {
	return `<Time xmlns="http://www.hikvision.com/ver20/XMLSchema" version="2.0">` +
		`<timeString>` + t.Format("2006-01-02T15:04:05") + offset + `</timeString>` +
		`<localTime>` + t.Format("2006-01-02 15:04:05") + `</localTime>` +
		`<timeZone>CST-8</timeZone>` +
		`</Time>`
}

func ntpDocXML(addr string) string {
	return `<NTPServerList xmlns="http://www.hikvision.com/ver20/XMLSchema" version="2.0">` +
		`<NtpServer><id>1</id><address>` + addr + `</address><port>123</port>` +
		`<enabled>false</enabled></NtpServer></NTPServerList>`
}

// fakeISAPIDevice serves a mutable time + ntpServers face and records PUTs.
type fakeISAPIDevice struct {
	timeDoc   string
	ntpDoc    string
	putPaths  []string
	putBodies []string
}

func (f *fakeISAPIDevice) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/ISAPI/System/time":
			w.Write([]byte(f.timeDoc))
		case r.Method == http.MethodPut && r.URL.Path == "/ISAPI/System/time":
			body := make([]byte, r.ContentLength)
			_, _ = r.Body.Read(body)
			f.putPaths = append(f.putPaths, r.URL.Path)
			f.putBodies = append(f.putBodies, string(body))
			w.Write([]byte(`<ResponseStatus><statusString>OK</statusString><statusCode>1</statusCode></ResponseStatus>`))
		case r.Method == http.MethodGet && r.URL.Path == "/ISAPI/System/time/ntpServers":
			w.Write([]byte(f.ntpDoc))
		case r.Method == http.MethodPut && r.URL.Path == "/ISAPI/System/time/ntpServers":
			body := make([]byte, r.ContentLength)
			_, _ = r.Body.Read(body)
			f.putPaths = append(f.putPaths, r.URL.Path)
			f.putBodies = append(f.putBodies, string(body))
			w.Write([]byte(`<ResponseStatus><statusString>OK</statusString><statusCode>1</statusCode></ResponseStatus>`))
		default:
			http.NotFound(w, r)
		}
	})
}

func TestISAPITimeHardening_CorrectsAndPointsNTP(t *testing.T) {
	// Device clock an hour behind (drifted between sparse NTP syncs — the
	// field failure this exists for). The wall clock MUST be built in the
	// zone the doc claims (+08:00): formatting a UTC runner's wall clock
	// with a hardcoded "+08:00" suffix silently shifts the fake 8h.
	dev := &fakeISAPIDevice{
		timeDoc: timeDocXML("+08:00", time.Now().In(time.FixedZone("CST", 8*3600)).Add(-time.Hour)),
		ntpDoc:  ntpDocXML("pool.ntp.example"),
	}
	ts := httptest.NewServer(dev.handler())
	defer ts.Close()
	ip := strings.TrimPrefix(ts.URL, "http://")

	out := isapiTimeHardening(context.Background(), ip, "admin", "pw", "192.0.2.10")
	if !out.TimeCorrected {
		t.Fatalf("expected a one-shot correction, got %+v (%s)", out, out.Detail)
	}
	if out.SkewSeconds < 3500 || out.SkewSeconds > 3700 {
		t.Errorf("skew = %v, want ~3600", out.SkewSeconds)
	}
	if !out.NTPConfigured || out.NTPServer != "192.0.2.10" {
		t.Errorf("ntp outcome = %+v", out)
	}
	// The NTP PUT carried the patched address + enabled switch.
	if len(dev.putBodies) < 2 {
		t.Fatalf("expected 2 PUTs, got %d", len(dev.putBodies))
	}
	if !strings.Contains(dev.putBodies[1], "<address>192.0.2.10</address>") {
		t.Errorf("ntp put body missing address: %s", dev.putBodies[1])
	}
	if !strings.Contains(dev.putBodies[1], "<enabled>true</enabled>") {
		t.Errorf("ntp put body did not enable: %s", dev.putBodies[1])
	}
	// The time PUT kept the doc shape (namespace + timeZone preserved).
	if !strings.Contains(dev.putBodies[0], `xmlns="http://www.hikvision.com/ver20/XMLSchema"`) ||
		!strings.Contains(dev.putBodies[0], "<timeZone>CST-8</timeZone>") {
		t.Errorf("time put lost doc shape: %s", dev.putBodies[0])
	}
}

func TestISAPITimeHardening_InSyncSkipsWrite(t *testing.T) {
	dev := &fakeISAPIDevice{
		timeDoc: timeDocXML("+08:00", time.Now().In(time.FixedZone("CST", 8*3600)).Add(300*time.Millisecond)),
		ntpDoc:  ntpDocXML("pool.ntp.example"),
	}
	ts := httptest.NewServer(dev.handler())
	defer ts.Close()

	out := isapiTimeHardening(context.Background(), strings.TrimPrefix(ts.URL, "http://"), "admin", "pw", "")
	if out.TimeCorrected {
		t.Errorf("sub-second skew must not trigger a write: %+v", out)
	}
	if out.NTPConfigured {
		t.Errorf("empty advertise must skip the NTP step: %+v", out)
	}
	if len(dev.putPaths) != 0 {
		t.Errorf("no PUTs expected, got %v", dev.putPaths)
	}
}

func TestResolveSNTPAdvertise_ExplicitWins(t *testing.T) {
	if got := resolveSNTPAdvertise(" 198.51.100.30 ", "192.0.2.200"); got != "198.51.100.30" {
		t.Errorf("explicit advertise = %q", got)
	}
	// Loopback device + derived source must not produce a loopback address.
	if got := resolveSNTPAdvertise("", "127.0.0.1"); got != "" && !strings.Contains(got, "127.") {
		t.Errorf("loopback device derive = %q", got)
	}
}
