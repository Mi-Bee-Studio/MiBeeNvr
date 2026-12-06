package onboarding

// isapi_time.go — zero-touch TIME hardening at adoption.
//
// GB/T 28181 has no platform→device time control, and cameras whose clocks
// drift for days between sparse device-NTP syncs produce visibly wrong OSD
// timestamps (field-observed: ~40s drift corrected only at 02:00). The
// adoption moment is the one place we hold device credentials AND can still
// cheaply reach the management surface, so Adopt runs this hardening:
//
//	1. GET /ISAPI/System/time → measure skew vs the NVR clock; |skew| ≥ 1s
//	   writes the NVR time back (PATCH the fetched doc — attribute- and
//	   namespace-preserving, same discipline as isapiSetNet).
//	2. Point the device NTP at the NVR's SNTP server (advertise address or
//	   route-derived) so it self-heals from then on.
//
// Failures are non-fatal by contract: the caller logs and records the
// outcome on AdoptResult; adoption itself never fails because of this.

import (
	"context"
	"fmt"
	"math"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// TimeHardenOutcome reports what the adoption time-hardening did.
type TimeHardenOutcome struct {
	TimeCorrected bool    `json:"time_corrected"`
	SkewSeconds   float64 `json:"skew_seconds,omitempty"`
	NTPConfigured bool    `json:"ntp_configured"`
	NTPServer     string  `json:"ntp_server,omitempty"`
	// Detail explains skips/failures (time doc unreadable, NTP doc absent…).
	Detail string `json:"detail,omitempty"`
}

// isapiTimeDoc is the parsed subset of GET /ISAPI/System/time we need.
// Hikvision carries <timeString> (RFC3339 with offset) and <localTime>
// (naive wall clock); older firmwares may carry only one of them.
type isapiTimeDoc struct {
	Raw       string
	TimeStr   string // <timeString> verbatim
	LocalTime string // <localTime> verbatim
	TimeZone  string // <timeZone> verbatim (POSIX TZ, e.g. "CST-8")
}

var (
	reTimeString   = regexp.MustCompile(`<timeString>([^<]*)</timeString>`)
	reLocalTime    = regexp.MustCompile(`<localTime>([^<]*)</localTime>`)
	reTimeZone     = regexp.MustCompile(`<timeZone>([^<]*)</timeZone>`)
	reNTPAddress   = regexp.MustCompile(`(<address>)([^<]*)(</address>)`)
	reNTPEnabledEl = regexp.MustCompile(`(<enabled>)([^<]*)(</enabled>)`)
)

func isapiFetchTime(ctx context.Context, ip, username, password string) (*isapiTimeDoc, error) {
	body, _, err := isapiGetAuthed(ctx, ip, username, password, "/ISAPI/System/time")
	if err != nil {
		return nil, err
	}
	raw := string(body)
	if !strings.Contains(raw, "<Time") {
		return nil, fmt.Errorf("ISAPI time doc unreadable: %s", truncateISAPI(body))
	}
	doc := &isapiTimeDoc{Raw: raw}
	if m := reTimeString.FindStringSubmatch(raw); m != nil {
		doc.TimeStr = m[1]
	}
	if m := reLocalTime.FindStringSubmatch(raw); m != nil {
		doc.LocalTime = m[1]
	}
	if m := reTimeZone.FindStringSubmatch(raw); m != nil {
		doc.TimeZone = m[1]
	}
	if doc.TimeStr == "" && doc.LocalTime == "" {
		return nil, fmt.Errorf("ISAPI time doc carries no time value: %s", truncateISAPI(body))
	}
	return doc, nil
}

// parseISAPITime tolerates the two Hikvision shapes: an offset-qualified
// RFC3339 string (preferred — skew measurement is exact) and the naive
// localTime wall clock (compared against the NVR's local wall clock; an
// NVR/device timezone mismatch then shows as a huge skew, which is honest —
// the fix writes the NVR's wall clock in the same shape anyway).
func parseISAPITime(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// isapiTimeHardening runs the two steps and reports the outcome. ntpServer
// is the address written into the device's NTP-server field; empty skips
// step 2 (advertise unresolvable).
func isapiTimeHardening(ctx context.Context, ip, username, password, ntpServer string) TimeHardenOutcome {
	out := TimeHardenOutcome{NTPServer: ntpServer}

	doc, err := isapiFetchTime(ctx, ip, username, password)
	if err != nil {
		out.Detail = err.Error()
		return out
	}

	// Step 1 — one-shot correction.
	now := time.Now()
	device, parseable := time.Time{}, false
	if doc.TimeStr != "" {
		device, parseable = parseISAPITime(doc.TimeStr)
	}
	if !parseable && doc.LocalTime != "" {
		device, parseable = parseISAPITime(doc.LocalTime)
	}
	if !parseable {
		out.Detail = "ISAPI time value unparseable: " + truncateISAPI([]byte(doc.TimeStr+" / "+doc.LocalTime))
		return out
	}
	skew := now.Sub(device)
	out.SkewSeconds = mathRound2(skew.Seconds())
	if skew.Abs() >= time.Second {
		if err := isapiPutTime(ctx, ip, username, password, doc, now); err != nil {
			out.Detail = "time write failed: " + err.Error()
			return out
		}
		out.TimeCorrected = true
	}

	// Step 2 — NTP pointing (self-heal from here on).
	if ntpServer == "" {
		if out.Detail == "" {
			out.Detail = "ntp server address unresolvable — one-shot correction only"
		}
		return out
	}
	if err := isapiPointNTP(ctx, ip, username, password, ntpServer); err != nil {
		if out.Detail == "" {
			out.Detail = "ntp write failed: " + err.Error()
		}
		return out
	}
	out.NTPConfigured = true
	return out
}

// isapiPutTime PATCHes the fetched doc's time values and PUTs it back —
// raw string surgery so namespaces/attributes/unknown elements survive.
func isapiPutTime(ctx context.Context, ip, username, password string, doc *isapiTimeDoc, now time.Time) error {
	raw := doc.Raw
	// timeString: offset-qualified RFC3339 in the device's OWN offset when its
	// string carried one (parseISAPITime yields a FixedZone for RFC3339 input;
	// naive input parses as UTC → the written value gains a +00:00 qualifier,
	// which Hikvision accepts as-is).
	if doc.TimeStr != "" {
		repl := now.Format("2006-01-02T15:04:05Z07:00")
		if t, ok := parseISAPITime(doc.TimeStr); ok {
			_, devOff := t.Zone()
			repl = now.In(time.FixedZone("DEV", devOff)).Format("2006-01-02T15:04:05Z07:00")
		}
		raw = reTimeString.ReplaceAllString(raw, "<timeString>"+repl+"</timeString>")
	}
	if doc.LocalTime != "" {
		// localTime is the naive wall clock in the DEVICE's timezone: preserve
		// its wall-clock offset vs the parsed timeString rather than writing
		// the NVR's local wall clock into a differently-zoned device.
		wall := now
		if doc.TimeStr != "" {
			if t, ok := parseISAPITime(doc.TimeStr); ok {
				_, devOff := t.Zone()
				_, nvrOff := now.Zone()
				wall = now.Add(time.Duration(devOff-nvrOff) * time.Second)
			}
		}
		raw = reLocalTime.ReplaceAllString(raw, "<localTime>"+wall.Format("2006-01-02 15:04:05")+"</localTime>")
	}
	_, err := isapiPutAuthed(ctx, ip, username, password, "/ISAPI/System/time", raw)
	return err
}

// isapiPointNTP GETs the NTP-server doc, points server #1 at ntpServer and
// PUTs it back. Fields the fetched doc does not carry (older firmwares) are
// left alone — the device keeps its own enable/interval semantics.
func isapiPointNTP(ctx context.Context, ip, username, password, ntpServer string) error {
	body, _, err := isapiGetAuthed(ctx, ip, username, password, "/ISAPI/System/time/ntpServers")
	if err != nil {
		return err
	}
	raw := string(body)
	if !strings.Contains(raw, "NtpServer") {
		return fmt.Errorf("ISAPI ntpServers doc unrecognized: %s", truncateISAPI(body))
	}
	patched := reNTPAddress.ReplaceAllString(raw, "${1}"+xmlEscape(ntpHostFromAdvertise(ntpServer))+"${3}")
	// Best-effort enable: when the doc carries an enable switch, switch it on
	// (Hikvision newer firmwares expose <enabled> per list / legacy ones don't).
	if reNTPEnabledEl.MatchString(patched) {
		patched = reNTPEnabledEl.ReplaceAllString(patched, "${1}true${3}")
	}
	if patched == raw {
		return fmt.Errorf("ISAPI ntpServers doc carried no address field to patch")
	}
	_, err = isapiPutAuthed(ctx, ip, username, password, "/ISAPI/System/time/ntpServers", patched)
	return err
}

// ntpHostFromAdvertise normalizes an advertise entry that may carry a port
// ("192.0.2.10" or "192.0.2.10:123") to the bare host NTP expects.
func ntpHostFromAdvertise(advertise string) string {
	if host, _, err := net.SplitHostPort(advertise); err == nil {
		return host
	}
	return advertise
}

// resolveSNTPAdvertise picks the address devices should use for the NVR's
// SNTP server: the explicit config entry wins; otherwise the source address
// the NVR itself would use to reach THIS device (UDP connect — no packet is
// sent). Empty result means "unknown" and the caller skips the NTP step.
func resolveSNTPAdvertise(advertise, deviceIP string) string {
	advertise = strings.TrimSpace(advertise)
	if advertise != "" {
		return advertise
	}
	conn, err := net.DialTimeout("udp", net.JoinHostPort(deviceIP, "9"), 2*time.Second)
	if err != nil {
		return ""
	}
	defer conn.Close()
	src, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || src.IP == nil {
		return ""
	}
	if src.IP.IsLoopback() && !net.ParseIP(deviceIP).IsLoopback() {
		return "" // reached the device through a loopback path — not an address devices can use
	}
	return src.IP.String()
}

func mathRound2(v float64) float64 {
	return math.Round(v*100) / 100
}

// xmlEscape is the minimal entity set for element text content.
func xmlEscape(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

// isapiPutAuthed issues an authenticated PUT and reports whether the device
// accepted it (Hikvision answers statusCode 1 / statusString OK).
func isapiPutAuthed(ctx context.Context, ip, username, password, path, body string) (bool, error) {
	respBody, err := isapiDoAuthed(ctx, ip, username, password, "PUT", path, body)
	if err != nil {
		return false, err
	}
	if strings.Contains(respBody, "<statusString>OK</statusString>") ||
		strings.Contains(respBody, "statusCode>1<") ||
		strings.Contains(respBody, `"statusCode":1`) {
		return true, nil
	}
	return false, fmt.Errorf("ISAPI put rejected: %s", truncateISAPI([]byte(respBody)))
}

// isapiGetAuthed GETs an ISAPI path, trying the request pair first and then
// "admin"+password (the ONVIF user and the device admin are independent
// tables — the isapiFetchInterfaceDoc discipline).
func isapiGetAuthed(ctx context.Context, ip, username, password, path string) ([]byte, string, error) {
	attempts := []string{username}
	if username != "admin" {
		attempts = append(attempts, "admin")
	}
	var lastErr error
	for _, u := range attempts {
		c := isapiDigestClient{base: &http.Transport{}, username: u, password: password}
		body, err := c.do(ctx, "GET", "http://"+ip+path, "", nil)
		if err != nil {
			lastErr = err
			continue
		}
		return body, u, nil
	}
	return nil, "", lastErr
}

// isapiDoAuthed PUTs with the same user-fallback discipline.
func isapiDoAuthed(ctx context.Context, ip, username, password, method, path, body string) (string, error) {
	attempts := []string{username}
	if username != "admin" {
		attempts = append(attempts, "admin")
	}
	var lastErr error
	for _, u := range attempts {
		c := isapiDigestClient{base: &http.Transport{}, username: u, password: password}
		respBody, err := c.do(ctx, method, "http://"+ip+path, "application/xml", []byte(body))
		if err != nil {
			lastErr = err
			continue
		}
		return string(respBody), nil
	}
	return "", lastErr
}
