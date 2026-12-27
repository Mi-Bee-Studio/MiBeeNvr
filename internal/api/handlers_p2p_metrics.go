package api

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	peer "github.com/Mi-Bee-Studio/MiBeeNvr/internal/p2psdk"
)

// Local time-series for the dashboard's P2P troubleshooting charts: a
// heartbeat line (only meaningful while bindings exist) and per-NVR-local-
// account connect-request / link-quality series. Bounded in memory; no
// credentials, addresses or commercial data.
const (
	p2pMetricRingCap    = 2880 // 24h at 30s granularity
	p2pMetricAccountCap = 16
)

type p2pHeartbeatSample struct {
	At          int64  `json:"at"` // unix ms
	HeartbeatOK bool   `json:"heartbeat_ok"`
	RttMs       int    `json:"rtt_ms,omitempty"`
	Online      bool   `json:"online"`
	BoundCount  int    `json:"bound_count"`
	Quota       int    `json:"quota"`
	Reason      string `json:"reason,omitempty"`
}

type p2pAccountMetrics struct {
	NvrAccount      string `json:"nvr_account"`
	AppAccount      string `json:"app_account"`
	ConnectRequests int    `json:"connect_requests"`
	ConnectSuccess  int    `json:"connect_success"`
	ConnectRejected int    `json:"connect_rejected"`
	LastRttMs       int    `json:"last_rtt_ms,omitempty"`
	LastMode        string `json:"last_mode,omitempty"`
	LastKbpsDown    int    `json:"last_kbps_down,omitempty"`
	LastKbpsUp      int    `json:"last_kbps_up,omitempty"`
	LastEvent       string `json:"last_event,omitempty"`
	LastAt          int64  `json:"last_at,omitempty"`
}

type p2pMetricsResponse struct {
	Heartbeat []p2pHeartbeatSample `json:"heartbeat"`
	Accounts  []p2pAccountMetrics  `json:"accounts"`
	Bound     int                  `json:"bound"`
	Quota     int                  `json:"quota"`
}

type p2pMetricsState struct {
	mu        sync.Mutex
	heartbeat []p2pHeartbeatSample
	accounts  map[string]*p2pAccountMetrics
}

var p2pMetrics p2pMetricsState

func (s *p2pMetricsState) appendHeartbeat(sample p2pHeartbeatSample) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heartbeat = append(s.heartbeat, sample)
	if len(s.heartbeat) > p2pMetricRingCap {
		s.heartbeat = s.heartbeat[len(s.heartbeat)-p2pMetricRingCap:]
	}
}

func (s *p2pMetricsState) account(nvrAccount string) *p2pAccountMetrics {
	if s.accounts == nil {
		s.accounts = make(map[string]*p2pAccountMetrics)
	}
	a, ok := s.accounts[nvrAccount]
	if !ok {
		if len(s.accounts) >= p2pMetricAccountCap {
			return nil
		}
		a = &p2pAccountMetrics{NvrAccount: nvrAccount}
		s.accounts[nvrAccount] = a
	}
	return a
}

// RecordP2pBindingSnapshot refreshes the per-local-account projection used by
// the dashboard charts; unbinding clears the former cloud-account label.
func (h *Handler) RecordP2pBindingSnapshot(snap p2pBindingSnapshot) {
	p2pMetrics.mu.Lock()
	defer p2pMetrics.mu.Unlock()
	if p2pMetrics.accounts == nil {
		p2pMetrics.accounts = make(map[string]*p2pAccountMetrics)
	}
	seen := make(map[string]bool, len(snap.Bindings))
	for _, b := range snap.Bindings {
		seen[b.NvrLocalAccount] = true
		a := p2pMetrics.account(b.NvrLocalAccount)
		if a != nil {
			a.AppAccount = b.AppAccountID
		}
	}
	for k, a := range p2pMetrics.accounts {
		if !seen[k] {
			a.AppAccount = ""
		}
	}
}

// RecordP2pHeartbeat stores one heartbeat observation.
func (h *Handler) RecordP2pHeartbeat(ext *peer.HeartbeatExt, rttMs int, ok bool, reason string) {
	sample := p2pHeartbeatSample{
		At:          time.Now().UnixMilli(),
		HeartbeatOK: ok,
		RttMs:       rttMs,
		Online:      ok,
		Reason:      reason,
	}
	if ext != nil {
		sample.BoundCount = ext.BoundCount
		sample.Quota = ext.Quota
	}
	p2pMetrics.appendHeartbeat(sample)
}

// recordP2pLinkMetric updates the per-local-account counters from a link event.
// Event.Detail is either the NVR-local account name or a reason code.
func (h *Handler) recordP2pLinkMetric(evType, detail string) {
	p2pMetrics.mu.Lock()
	defer p2pMetrics.mu.Unlock()
	m := h.bindingMirrorSnapshot()
	account := ""
	for _, b := range m.Bindings {
		if b.NvrLocalAccount == detail || b.AppAccountID == detail {
			account = b.NvrLocalAccount
			break
		}
	}
	if account == "" && len(m.Bindings) == 1 {
		account = m.Bindings[0].NvrLocalAccount
	}
	if account == "" {
		account = "admin"
	}
	a := p2pMetrics.account(account)
	if a == nil {
		return
	}
	a.LastEvent = evType
	a.LastAt = time.Now().UnixMilli()
	switch evType {
	case "connect_request":
		a.ConnectRequests++
	case "tunnel_up":
		a.ConnectSuccess++
	case "rejected":
		a.ConnectRejected++
	}
}

// handleGetP2pMetrics serves the dashboard's heartbeat and per-account charts.
func (h *Handler) handleGetP2pMetrics(w http.ResponseWriter, r *http.Request) {
	hours := 24
	if raw := r.URL.Query().Get("hours"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 168 {
			hours = n
		}
	}
	cutoff := time.Now().Add(-time.Duration(hours) * time.Hour).UnixMilli()
	m := h.bindingMirrorSnapshot()
	p2pMetrics.mu.Lock()
	hb := make([]p2pHeartbeatSample, 0, len(p2pMetrics.heartbeat))
	for _, s := range p2pMetrics.heartbeat {
		if s.At >= cutoff {
			hb = append(hb, s)
		}
	}
	accounts := make([]p2pAccountMetrics, 0, len(p2pMetrics.accounts))
	for _, a := range p2pMetrics.accounts {
		accounts = append(accounts, *a)
	}
	p2pMetrics.mu.Unlock()
	writeJSON(w, http.StatusOK, p2pMetricsResponse{
		Heartbeat: hb, Accounts: accounts, Bound: m.BoundCount, Quota: m.Quota,
	})
}
