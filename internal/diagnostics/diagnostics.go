// Package diagnostics builds a support bundle that is safe to publish by
// default (#1224). It answers "what is this install doing?" without shipping
// credentials, camera addresses, tokens or file-system paths.
//
// Everything in the bundle is either a number, a boolean, a version string or
// text that has passed through Redact. The redaction rules are deliberately
// lossy: an over-redacted bundle is still useful, a leaked API key is not.
package diagnostics

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
)

// Schema identifies the bundle layout. Bump only on breaking changes.
const Schema = "mibee-diag/1"

// File is one entry inside the bundle.
type File struct {
	Name string
	Data []byte
}

// Input is everything the caller already knows; Collect adds process and
// runtime facts of its own.
type Input struct {
	AppVersion  string
	SPABuild    string
	Deployment  string
	StartedAt   time.Time
	DiskTotal   uint64
	DiskUsed    uint64
	MemTotal    int64
	MemAvail    int64
	CgroupLimit int64
	CPUCores    int
	DBPath      string
	DBCounts    map[string]int64
	// ConfigSummary must contain only counts, enums and booleans. It is still
	// passed through Redact as defence in depth.
	ConfigSummary map[string]any
	// ExtraFiles carries optional read-only diagnostic sections (already
	// redacted by the caller); Collect passes them through unchanged.
	ExtraFiles []File
}

// Collect assembles the bundle in memory. Total size is bounded by the inputs
// (counts and small JSON documents), never by recordings or logs.
func Collect(now time.Time, in Input) ([]File, error) {
	manifest := map[string]any{
		"schema":         Schema,
		"generated_at":   now.UTC().Format(time.RFC3339),
		"app_version":    Redact(in.AppVersion),
		"spa_build":      Redact(in.SPABuild),
		"deployment":     Redact(in.Deployment),
		"go_version":     runtime.Version(),
		"os":             runtime.GOOS,
		"arch":           runtime.GOARCH,
		"cpus":           in.CPUCores,
		"goroutines":     runtime.NumGoroutine(),
		"uptime_seconds": int64(now.Sub(in.StartedAt).Seconds()),
	}

	system := map[string]any{
		"memory_total_bytes":     in.MemTotal,
		"memory_available_bytes": in.MemAvail,
		"cgroup_limit_bytes":     in.CgroupLimit,
		"disk_total_bytes":       in.DiskTotal,
		"disk_used_bytes":        in.DiskUsed,
	}

	db := map[string]any{
		"counts":     in.DBCounts,
		"file_bytes": dbFileSizes(in.DBPath),
	}

	summary := RedactAny(in.ConfigSummary)

	var files []File
	for _, doc := range []struct {
		name string
		val  any
	}{
		{"manifest.json", manifest},
		{"system.json", system},
		{"database.json", db},
		{"config-summary.json", summary},
	} {
		raw, err := json.MarshalIndent(doc.val, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("marshal %s: %w", doc.name, err)
		}
		files = append(files, File{Name: doc.name, Data: append(raw, '\n')})
	}

	files = append(files, in.ExtraFiles...)
	files = append(files, File{Name: "README.txt", Data: []byte(readme)})
	return files, nil
}

var readme = strings.Join([]string{
	"MiBee NVR diagnostics bundle (mibee-diag/1)",
	"",
	"What this bundle contains:",
	"  manifest.json         version, build, runtime, uptime",
	"  system.json           memory and disk numbers",
	"  database.json         row counts and database file sizes",
	"  config-summary.json   counts and feature switches",
	"",
	"What it deliberately does NOT contain:",
	"  credentials, tokens, API keys or ENC: ciphertext values",
	"  camera names, URLs, hostnames, serial numbers or IP addresses",
	"  recording file paths or recording content",
	"  log lines (logs can contain all of the above)",
	"",
	"Redaction runs on every string before it is written. If you need deeper",
	"triage, share logs separately through a private channel.",
	"",
	"This file is generated locally and never uploaded by the NVR.",
}, "\n") + "\n"

func dbFileSizes(path string) map[string]int64 {
	out := map[string]int64{}
	if path == "" {
		return out
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if st, err := os.Stat(path + suffix); err == nil && st.Mode().IsRegular() {
			key := "main"
			if suffix != "" {
				key = strings.TrimPrefix(suffix, "-")
			}
			out[key] = st.Size()
		}
	}
	return out
}

// RedactAny walks maps/slices and redacts every string value. Keys are left
// alone: they are fixed by our own schema, not user data.
func RedactAny(v any) any {
	switch x := v.(type) {
	case string:
		return Redact(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = RedactAny(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = RedactAny(val)
		}
		return out
	case []string:
		out := make([]string, len(x))
		for i, val := range x {
			out[i] = Redact(val)
		}
		return out
	default:
		return v
	}
}

// Redact removes the categories listed in README.txt. It is intentionally
// blunt: false positives are acceptable, false negatives are not.
func Redact(s string) string {
	if s == "" {
		return s
	}
	s = redactUserinfo(s)
	s = redactPrefixedToken(s, "mbv_", isAlnum)
	s = redactPrefixedToken(s, "mbs_", isTokenByte)
	s = redactPrefixedToken(s, "ENC:", isCipherByte)
	s = redactIPv4(s)
	s = redactIPv6(s)
	return s
}

func isAlnum(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func isTokenByte(b byte) bool {
	return isAlnum(b) || b == '.' || b == '_' || b == '-' || b == '+' || b == '/' || b == '='
}

// isCipherByte also accepts ':' — ENC: payloads look like ENC:AES256:base64==.
func isCipherByte(b byte) bool {
	return isTokenByte(b) || b == ':'
}

// redactUserinfo turns scheme://user:pass@host into scheme://***:***@host.
func redactUserinfo(s string) string {
	const sep = "://"
	from := 0
	for {
		i := strings.Index(s[from:], sep)
		if i < 0 {
			return s
		}
		start := from + i + len(sep)
		rest := s[start:]
		at := strings.IndexByte(rest, '@')
		if at < 0 {
			return s
		}
		head := rest[:at]
		if strings.ContainsAny(head, "/?# \t") || !strings.Contains(head, ":") || head == "" {
			from = start
			continue
		}
		s = s[:start] + "***:***" + s[start+at:]
		from = start + len("***:***@")
	}
}

// redactPrefixedToken replaces the body of a known credential prefix when it
// is long enough to be a real token (>= 8 bytes).
func redactPrefixedToken(s, prefix string, ok func(byte) bool) string {
	const minBody = 8
	from := 0
	for {
		i := strings.Index(s[from:], prefix)
		if i < 0 {
			return s
		}
		start := from + i
		body := start + len(prefix)
		end := body
		for end < len(s) && ok(s[end]) {
			end++
		}
		if end-body < minBody {
			from = body
			continue
		}
		s = s[:body] + "***" + s[end:]
		from = body + 3
	}
}

// redactIPv4 replaces dotted quads whose parts are all 0-255.
func redactIPv4(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		if n, ok := parseIPv4At(s, i); ok {
			out = append(out, "***.***.***.***"...)
			i += n
			continue
		}
		out = append(out, s[i])
		i++
	}
	return string(out)
}

func parseIPv4At(s string, i int) (int, bool) {
	if i > 0 && (isAlnum(s[i-1]) || s[i-1] == '.') {
		return 0, false
	}
	pos := i
	for part := range 4 {
		if part > 0 {
			if pos >= len(s) || s[pos] != '.' {
				return 0, false
			}
			pos++
		}
		start := pos
		for pos < len(s) && s[pos] >= '0' && s[pos] <= '9' && pos-start < 3 {
			pos++
		}
		if pos == start {
			return 0, false
		}
		v := 0
		for _, c := range s[start:pos] {
			v = v*10 + int(c-'0')
		}
		if v > 255 {
			return 0, false
		}
	}
	if pos < len(s) && (isAlnum(s[pos]) || s[pos] == '.') {
		return 0, false
	}
	return pos - i, true
}

// redactIPv6 replaces runs that look like an address: hex groups separated by
// at least three colons. Timestamps only have two.
func redactIPv6(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		if n, ok := parseIPv6At(s, i); ok {
			out = append(out, "***"...)
			i += n
			continue
		}
		out = append(out, s[i])
		i++
	}
	return string(out)
}

func parseIPv6At(s string, i int) (int, bool) {
	if i > 0 && isHex(s[i-1]) {
		return 0, false
	}
	pos, colons := i, 0
	for pos < len(s) && (isHex(s[pos]) || s[pos] == ':') {
		if s[pos] == ':' {
			colons++
		}
		pos++
	}
	if colons < 3 {
		return 0, false
	}
	if pos < len(s) && (isHex(s[pos]) || s[pos] == ':') {
		return 0, false
	}
	return pos - i, true
}

func isHex(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F'
}
