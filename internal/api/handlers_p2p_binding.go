package api

// handlers_p2p_binding.go — #178 NVR-side QR binding management.
//
// GET  /api/p2p/binding          → QR payload (signed for the logged-in NVR
//                                   local account, 5 min TTL) + bindings/quota
// POST /api/p2p/binding/qr       → regenerate a fresh QR payload
// POST /api/p2p/binding/unbind   → NVR admin unbind one bound account on the
//                                   platform (frees the local-account slot)
//
// RBAC: every /api/p2p* route requires the admin role (middleware RBAC), so
// binding/unbinding is administrator-authorized on the NVR itself.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/middleware"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/p2p"
)

const (
	p2pBindingQRTTL = 5 * time.Minute
	// Fallback when the platform has not delivered an authoritative quota.
	p2pBindingDefaultQuota  = 1
	p2pBindingPlatformTries = 1
)

type p2pBindingEntryView struct {
	NvrLocalAccount string `json:"nvr_local_account"`
	AppAccountID    string `json:"app_account_id"`
	AuthorizedBy    string `json:"authorized_by,omitempty"`
	CreatedAt       string `json:"created_at,omitempty"`
}

type p2pBindingView struct {
	ProductID     string                `json:"product_id"`
	DeviceID      string                `json:"device_id"`
	NvrAccount    string                `json:"nvr_account"`
	QrPayload     string                `json:"qr_payload"`
	QrExpiresAt   string                `json:"qr_expires_at"`
	Enrolled      bool                  `json:"enrolled"`
	PlatformOK    bool                  `json:"platform_ok"`
	PlatformError string                `json:"platform_error,omitempty"`
	Bindings      []p2pBindingEntryView `json:"bindings"`
	BoundCount    int                   `json:"bound_count"`
	Quota         int                   `json:"quota"`
	Remaining     int                   `json:"remaining"`
}

// p2pBindingTokenCache caches the short-lived device access token used by
// the binding view/unbind calls. Minting goes through the platform re-enroll
// challenge which is rate limited per device (6/hour), so polling the binding
// card must reuse the cached token instead of minting on every request.
type p2pBindingTokenCache struct {
	mu        sync.Mutex
	token     string
	expiresAt time.Time
}

// bindingAccessToken returns a cached device access token or mints a new one.
func (h *Handler) bindingAccessToken(
	ctx context.Context, base, productID, deviceID, keyPath string,
) (string, error) {
	h.p2pBindingTokens.mu.Lock()
	if tok := h.p2pBindingTokens.token; tok != "" &&
		time.Now().Add(time.Minute).Before(h.p2pBindingTokens.expiresAt) {
		h.p2pBindingTokens.mu.Unlock()
		return tok, nil
	}
	h.p2pBindingTokens.mu.Unlock()
	tok, exp, err := p2p.MintDeviceAccessTokenWithExpiry(ctx, base, productID, deviceID, keyPath)
	if err != nil {
		return "", err
	}
	h.p2pBindingTokens.mu.Lock()
	h.p2pBindingTokens.token = tok
	h.p2pBindingTokens.expiresAt = exp
	h.p2pBindingTokens.mu.Unlock()
	return tok, nil
}

func (h *Handler) invalidateBindingAccessToken() {
	h.p2pBindingTokens.mu.Lock()
	h.p2pBindingTokens.token = ""
	h.p2pBindingTokens.expiresAt = time.Time{}
	h.p2pBindingTokens.mu.Unlock()
}

func isUnauthorizedPlatformError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "status 401")
}

func (h *Handler) p2pBindingSettings() (productID, serverURL, peerID, keyPath string) {
	if h.config == nil {
		return "", "", "", ""
	}
	productID = strings.TrimSpace(h.config.P2P.ProductID)
	if productID == "" {
		productID = "mibeenvr"
	}
	serverURL = strings.TrimSpace(h.config.P2P.ServerURL)
	peerID = strings.TrimSpace(h.config.P2P.PeerID)
	keyPath = strings.TrimSpace(h.config.P2P.DeviceKeyPath)
	if keyPath == "" {
		keyPath = DeviceKeyPathFor(h.configPath)
	}
	return productID, serverURL, peerID, keyPath
}

func (h *Handler) currentNvrAdminAccount(r *http.Request) string {
	if id, ok := middleware.IdentityFrom(r.Context()); ok && strings.TrimSpace(id.Username) != "" {
		return strings.TrimSpace(id.Username)
	}
	return "admin"
}

func (h *Handler) handleGetP2PBinding(w http.ResponseWriter, r *http.Request) {
	h.serveP2PBindingView(w, r, true)
}

// handleGetP2PBindingStatus returns bindings/quota only — polling this does
// not rotate the QR currently displayed on the page.
func (h *Handler) handleGetP2PBindingStatus(w http.ResponseWriter, r *http.Request) {
	h.serveP2PBindingView(w, r, false)
}

// handleRefreshP2PBindingQR regenerates the QR (fresh nonce + expiry).
func (h *Handler) handleRefreshP2PBindingQR(w http.ResponseWriter, r *http.Request) {
	h.serveP2PBindingView(w, r, true)
}

func (h *Handler) serveP2PBindingView(w http.ResponseWriter, r *http.Request, withQR bool) {
	if h.config == nil {
		WriteError(w, http.StatusInternalServerError, "config not available")
		return
	}
	productID, serverURL, peerID, keyPath := h.p2pBindingSettings()
	nvrAccount := h.currentNvrAdminAccount(r)
	priv, err := p2p.LoadDeviceKey(keyPath)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "device key unavailable: "+err.Error())
		return
	}
	deviceID := p2p.StableDeviceID(peerID, priv)
	view := p2pBindingView{
		ProductID: productID, DeviceID: deviceID, NvrAccount: nvrAccount,
		Bindings: []p2pBindingEntryView{}, Quota: p2pBindingDefaultQuota,
	}
	if withQR {
		qr, expUnix, qrErr := p2p.BuildBindingQR(priv, productID, deviceID, nvrAccount, p2pBindingQRTTL)
		if qrErr != nil {
			WriteError(w, http.StatusInternalServerError, "generate binding qr: "+qrErr.Error())
			return
		}
		view.QrPayload = qr
		view.QrExpiresAt = time.Unix(expUnix, 0).UTC().Format(time.RFC3339)
	}
	// Platform state (bindings + service-issued quota) is fetched with a
	// short-lived device token when the NVR is already enrolled.
	if peerID != "" && serverURL != "" {
		view.Enrolled = true
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		if err := h.RefreshBindingState(ctx); err != nil {
			view.PlatformError = err.Error()
		} else {
			view.PlatformOK = true
			m := h.bindingMirrorSnapshot()
			view.Bindings = m.Bindings
			view.BoundCount = m.BoundCount
			view.Quota = m.Quota
			view.Remaining = m.Remaining
		}
	}
	writeJSON(w, http.StatusOK, view)
}

// RefreshBindingState synchronises the NVR's binding mirror with the
// authoritative platform state and drives the long-connection lifecycle.
// Safe to call from both the UI and the background sync loop; the short-lived
// device token is cached until near expiry so polling never trips re-enroll
// rate limits.
func (h *Handler) RefreshBindingState(ctx context.Context) error {
	if h.config == nil {
		return fmt.Errorf("config not available")
	}
	productID, serverURL, peerID, keyPath := h.p2pBindingSettings()
	if peerID == "" || serverURL == "" {
		return fmt.Errorf("device is not enrolled")
	}
	priv, err := p2p.LoadDeviceKey(keyPath)
	if err != nil {
		return fmt.Errorf("device key: %w", err)
	}
	deviceID := p2p.StableDeviceID(peerID, priv)
	base := p2p.EnrollHTTPBase(serverURL)
	access, err := h.bindingAccessToken(ctx, base, productID, deviceID, keyPath)
	if err != nil {
		h.applyBindingMirror(p2pBindingSnapshot{}, false, "platform token: "+err.Error())
		return fmt.Errorf("platform token: %w", err)
	}
	snap, err := fetchPlatformBindings(ctx, base, access)
	if isUnauthorizedPlatformError(err) {
		h.invalidateBindingAccessToken()
		if access2, e2 := h.bindingAccessToken(ctx, base, productID, deviceID, keyPath); e2 == nil {
			snap, err = fetchPlatformBindings(ctx, base, access2)
		}
	}
	if err != nil {
		h.applyBindingMirror(p2pBindingSnapshot{}, false, err.Error())
		return err
	}
	h.applyBindingMirror(snap, true, "")
	return nil
}

// syncLegacyAssociation keeps the legacy M1 association.display_name slot in
// sync with live platform bindings (#178 QR binding). Without this, switching
// the bound App account leaves the old p2p-test name in /api/p2p/viewer.
func (h *Handler) syncLegacyAssociation(bindings []p2pBindingEntryView) {
	if h.config == nil {
		return
	}
	want := ""
	if len(bindings) > 0 {
		want = bindings[0].AppAccountID
	}
	cur := ""
	if h.config.P2P.Association != nil && h.config.P2P.Association.Confirmed != nil {
		cur = h.config.P2P.Association.Confirmed.DisplayName
	}
	if want == cur {
		return
	}
	if want == "" {
		h.config.P2P.Association = nil
	} else {
		h.config.P2P.Association = &config.P2PAssociationState{
			Confirmed: &config.P2PAssociationEntry{
				PlatformUserID:   want,
				PlatformUsername: want,
				DisplayName:      want,
				RequestID:        h.config.P2P.PeerID,
				At:               time.Now().UTC(),
			},
		}
	}
	if err := h.saveAssociation(); err != nil {
		logger.Warn("sync legacy p2p association failed", "error", err)
	}
}

// p2pBindingSnapshot is the authoritative platform state for one device.
type p2pBindingSnapshot struct {
	Bindings      []p2pBindingEntryView `json:"bindings"`
	Quota         int                   `json:"quota"`
	QuotaSource   string                `json:"quota_source,omitempty"`
	QuotaRevision int                   `json:"quota_revision,omitempty"`
}

// p2pBindingMirror is the NVR-local projection of the platform bindings.
// It is rebuilt from the authoritative snapshot on every sync; no M1
// single-slot association field is authoritative anymore.
type p2pBindingMirror struct {
	Bindings      []p2pBindingEntryView `json:"bindings"`
	BoundCount    int                   `json:"bound_count"`
	Quota         int                   `json:"quota"`
	Remaining     int                   `json:"remaining"`
	QuotaSource   string                `json:"quota_source,omitempty"`
	QuotaRevision int                   `json:"quota_revision,omitempty"`
	Digest        string                `json:"bindings_digest,omitempty"`
	SyncedAt      time.Time             `json:"synced_at,omitempty"`
	PlatformOK    bool                  `json:"platform_ok"`
	PlatformError string                `json:"platform_error,omitempty"`
}

func bindingDigest(bindings []p2pBindingEntryView, quota, revision int) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%d:%d|", quota, revision)
	for _, b := range bindings {
		_, _ = fmt.Fprintf(h, "%s=%s|", b.NvrLocalAccount, b.AppAccountID)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func (h *Handler) bindingMirrorSnapshot() p2pBindingMirror {
	h.p2pMirrorMu.RLock()
	defer h.p2pMirrorMu.RUnlock()
	m := h.p2pMirror
	m.Bindings = append([]p2pBindingEntryView{}, m.Bindings...)
	return m
}

// applyBindingMirror atomically updates the local projection, keeps the legacy
// read-only association field consistent, and drives the long-connection
// lifecycle from the authoritative binding count.
func (h *Handler) applyBindingMirror(snap p2pBindingSnapshot, platformOK bool, platformErr string) {
	bindings := append([]p2pBindingEntryView{}, snap.Bindings...)
	quota := snap.Quota
	if quota <= 0 {
		quota = p2pBindingDefaultQuota
	}
	bound := len(bindings)
	m := p2pBindingMirror{
		Bindings:      bindings,
		BoundCount:    bound,
		Quota:         quota,
		Remaining:     max(0, quota-bound),
		QuotaSource:   snap.QuotaSource,
		QuotaRevision: snap.QuotaRevision,
		Digest:        bindingDigest(bindings, quota, snap.QuotaRevision),
		SyncedAt:      time.Now().UTC(),
		PlatformOK:    platformOK,
		PlatformError: platformErr,
	}
	h.p2pMirrorMu.Lock()
	h.p2pMirror = m
	h.p2pMirrorMu.Unlock()
	h.RecordP2pBindingSnapshot(snap)
	if platformOK {
		h.syncLegacyAssociation(bindings)
	}
	if h.p2pAgent != nil {
		h.p2pAgent.SetBindingState(bound, quota, m.Digest)
	}
}

// handleGetP2PBindings exposes the per-local-account binding mirror and the
// platform-issued quota. Read-only: never rotates the QR or mutates the link.
func (h *Handler) handleGetP2PBindings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.bindingMirrorSnapshot())
}

func fetchPlatformBindings(ctx context.Context, base, access string) (p2pBindingSnapshot, error) {
	var lastErr error
	for range p2pBindingPlatformTries {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/device/bindings", nil)
		if err != nil {
			return p2pBindingSnapshot{}, err
		}
		req.Header.Set("Authorization", "Bearer "+access)
		req.Header.Set("Accept", "application/json")
		resp, err := (&http.Client{Timeout: 12 * time.Second}).Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("platform bindings status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
			continue
		}
		var snap p2pBindingSnapshot
		if decErr := json.Unmarshal(body, &snap); decErr != nil {
			return p2pBindingSnapshot{}, fmt.Errorf("platform bindings decode: %w", decErr)
		}
		if snap.Bindings == nil {
			snap.Bindings = []p2pBindingEntryView{}
		}
		return snap, nil
	}
	return p2pBindingSnapshot{}, lastErr
}

// handleUnbindP2PBinding calls the platform's device-authenticated unbind for
// one NVR-local account. Must succeed on the platform before the UI reports
// the slot as free (fail closed).
func (h *Handler) handleUnbindP2PBinding(w http.ResponseWriter, r *http.Request) {
	if h.config == nil {
		WriteError(w, http.StatusInternalServerError, "config not available")
		return
	}
	var body struct {
		NvrAccount      string `json:"nvr_account"`
		NvrLocalAccount string `json:"nvr_local_account"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	nvrAccount := strings.TrimSpace(body.NvrAccount)
	if nvrAccount == "" {
		nvrAccount = strings.TrimSpace(body.NvrLocalAccount)
	}
	if nvrAccount == "" {
		WriteError(w, http.StatusBadRequest, "nvr_account is required")
		return
	}
	productID, serverURL, peerID, keyPath := h.p2pBindingSettings()
	if serverURL == "" || peerID == "" {
		WriteError(w, http.StatusConflict, "device is not enrolled on the platform")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	base := p2p.EnrollHTTPBase(serverURL)
	priv, err := p2p.LoadDeviceKey(keyPath)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "device key unavailable: "+err.Error())
		return
	}
	deviceID := p2p.StableDeviceID(peerID, priv)
	access, err := h.bindingAccessToken(ctx, base, productID, deviceID, keyPath)
	if err != nil {
		WriteError(w, http.StatusBadGateway, "platform token failed: "+err.Error())
		return
	}
	raw, _ := json.Marshal(map[string]string{"nvr_account": nvrAccount})
	doUnbind := func(token string) (int, []byte, error) {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost,
			base+"/api/device/bindings/unbind", bytes.NewReader(raw))
		if reqErr != nil {
			return 0, nil, reqErr
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, doErr := (&http.Client{Timeout: 15 * time.Second}).Do(req)
		if doErr != nil {
			return 0, nil, doErr
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		return resp.StatusCode, body, nil
	}
	status, respBody, err := doUnbind(access)
	if err != nil {
		WriteError(w, http.StatusBadGateway, "platform unbind failed: "+err.Error())
		return
	}
	if status == http.StatusUnauthorized {
		h.invalidateBindingAccessToken()
		if access2, e2 := h.bindingAccessToken(ctx, base, productID, deviceID, keyPath); e2 == nil {
			status, respBody, err = doUnbind(access2)
			if err != nil {
				WriteError(w, http.StatusBadGateway, "platform unbind failed: "+err.Error())
				return
			}
		}
	}
	if status == http.StatusNotFound {
		WriteError(w, http.StatusNotFound, "binding not found")
		return
	}
	if status != http.StatusOK {
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("platform unbind status %d: %s",
			status, strings.TrimSpace(string(respBody))))
		return
	}
	var out map[string]any
	if decErr := json.Unmarshal(respBody, &out); decErr != nil {
		WriteError(w, http.StatusBadGateway, "platform unbind response invalid")
		return
	}
	writeJSON(w, http.StatusOK, out)
}
