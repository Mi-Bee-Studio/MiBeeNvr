package camerasapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/xiaomi"
)

// --- Xiaomi cloud endpoints ---

func (s *server) handleXiaomiAuth(w http.ResponseWriter, r *http.Request) {
	if s.deps.CloudProxy == nil {
		WriteError(w, http.StatusServiceUnavailable, "xiaomi cloud not available")
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Region   string `json:"region,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Username == "" || req.Password == "" {
		WriteError(w, http.StatusBadRequest, "username and password are required")
		return
	}

	region := req.Region
	if region == "" {
		region = "cn"
	}

	result, verification, err := s.deps.CloudProxy.SignIn(r.Context(), req.Username, req.Password, region)
	if err != nil {
		// 502, NOT 401: the caller's NVR session is fine — the UPSTREAM cloud
		// rejected the Xiaomi credentials. 401 here made the frontend's global
		// handler clear the NVR session and bounce the user to the login page
		// on a typo'd Xiaomi password (#1014).
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("authentication failed: %v", err))
		return
	}

	if verification != nil {
		writeJSON(w, http.StatusAccepted, verificationToResponse(verification))
		return
	}

	s.saveXiaomiToken(result)

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"user_id": result.UserID,
	})
}

func (s *server) handleXiaomiCaptcha(w http.ResponseWriter, r *http.Request) {
	if s.deps.CloudProxy == nil {
		WriteError(w, http.StatusServiceUnavailable, "xiaomi cloud not available")
		return
	}

	var req struct {
		SessionID   string `json:"session_id"`
		CaptchaCode string `json:"captcha_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.SessionID == "" || req.CaptchaCode == "" {
		WriteError(w, http.StatusBadRequest, "session_id and captcha_code are required")
		return
	}

	result, verification, err := s.deps.CloudProxy.SubmitCaptcha(r.Context(), req.SessionID, req.CaptchaCode)
	if err != nil {
		// 502 not 401 — upstream rejection, the NVR session is fine (#1014).
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("captcha verification failed: %v", err))
		return
	}

	if verification != nil {
		writeJSON(w, http.StatusAccepted, verificationToResponse(verification))
		return
	}

	s.saveXiaomiToken(result)

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"user_id": result.UserID,
	})
}

func (s *server) handleXiaomiVerify(w http.ResponseWriter, r *http.Request) {
	if s.deps.CloudProxy == nil {
		WriteError(w, http.StatusServiceUnavailable, "xiaomi cloud not available")
		return
	}

	var req struct {
		SessionID string `json:"session_id"`
		Ticket    string `json:"ticket"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.SessionID == "" || req.Ticket == "" {
		WriteError(w, http.StatusBadRequest, "session_id and ticket are required")
		return
	}

	result, verification, err := s.deps.CloudProxy.SubmitVerify(r.Context(), req.SessionID, req.Ticket)
	if err != nil {
		// 502 not 401 — upstream rejection, the NVR session is fine (#1014).
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("verification failed: %v", err))
		return
	}

	if verification != nil {
		writeJSON(w, http.StatusAccepted, verificationToResponse(verification))
		return
	}

	s.saveXiaomiToken(result)

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"user_id": result.UserID,
	})
}

func (s *server) handleXiaomiDevices(w http.ResponseWriter, r *http.Request) {
	if s.deps.CloudProxy == nil {
		WriteError(w, http.StatusServiceUnavailable, "xiaomi cloud not available")
		return
	}

	if s.deps.Config == nil || s.deps.Config.Xiaomi.Token == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"devices": []CloudDeviceInfo{},
			"message": "not authenticated",
		})
		return
	}

	devices, err := s.deps.CloudProxy.ListDevices(r.Context())
	if err != nil {
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("failed to get devices: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"devices": devices,
	})
}

// handleXiaomiSync syncs Xiaomi cloud device info (name, model, MAC) to NVR camera config.
// It fetches all devices from Xiaomi cloud, matches them to existing NVR cameras by DID,
// and updates name, model, brand, and serial_number (MAC). Returns count of synced cameras.
func (s *server) handleXiaomiSync(w http.ResponseWriter, r *http.Request) {
	if s.deps.CloudProxy == nil {
		WriteError(w, http.StatusServiceUnavailable, "xiaomi cloud not available")
		return
	}
	if s.deps.Config == nil || s.deps.Config.Xiaomi.Token == "" {
		// 409 not 401 — "log into Xiaomi first" is a precondition, not an
		// NVR-session failure; 401 bounced the user to the login page (#1014).
		WriteError(w, http.StatusConflict, "xiaomi cloud not authenticated")
		return
	}
	if s.deps.Cam == nil {
		WriteError(w, http.StatusInternalServerError, "camera manager not available")
		return
	}

	devices, err := s.deps.CloudProxy.ListDevices(r.Context())
	if err != nil {
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("failed to get devices: %v", err))
		return
	}

	deviceByDID := make(map[string]*CloudDeviceInfo, len(devices))
	for i := range devices {
		deviceByDID[devices[i].DID] = &devices[i]
	}

	synced := 0
	for i := range s.deps.Config.Cameras {
		cam := &s.deps.Config.Cameras[i]
		if cam.Protocol != "xiaomi" {
			continue
		}

		did := cam.DID
		if did == "" {
			did = extractDIDFromURL(cam.URL)
		}
		if did == "" {
			continue
		}

		dev, ok := deviceByDID[did]
		if !ok {
			continue
		}

		updates := camera.CameraUpdate{
			Name:         &dev.Name,
			Model:        &dev.Model,
			Brand:        strPtr("Xiaomi"),
			SerialNumber: &dev.MAC,
		}

		if _, err := s.deps.Cam.UpdateCamera(context.Background(), cam.ID, updates); err != nil {
			logger.Warn("failed to sync xiaomi camera", "camera_id", cam.ID, "did", did, "error", err)
			continue
		}
		synced++
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"synced": synced,
		"total":  len(deviceByDID),
	})
}

func (s *server) handleCheckVendor(w http.ResponseWriter, r *http.Request) {
	if s.deps.CloudProxy == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"vendor":     "unknown",
			"compatible": true,
		})
		return
	}
	if s.deps.Config == nil || s.deps.Config.Xiaomi.Token == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"vendor":     "unknown",
			"compatible": true,
		})
		return
	}

	did := r.URL.Query().Get("did")
	if did == "" {
		WriteError(w, http.StatusBadRequest, "did parameter required")
		return
	}

	vendor, err := s.deps.CloudProxy.CheckVendor(r.Context(), did)
	if err != nil {
		// For errors, return unknown/compatible (don't block on uncertainty)
		writeJSON(w, http.StatusOK, map[string]any{
			"vendor":     "unknown",
			"compatible": true,
		})
		return
	}

	// Both CS2 and TUTK vendors are supported as of v0.9.0 (TUTK transport ported
	// from go2rtc — see internal/tutk/). Only return compatible=false for vendors
	// we genuinely cannot handle. Resolves issue #64: the pre-add gate was still
	// blocking TUTK cameras with a "not supported" message even though recording
	// worked once the user bypassed the warning dialog.
	compatible := xiaomi.VendorSupported(vendor)
	resp := map[string]any{
		"vendor":     vendor,
		"compatible": compatible,
	}
	if !compatible {
		resp["message"] = fmt.Sprintf("Xiaomi transport %q is not supported yet", vendor)
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleXiaomiQRStart opens a Mi-Home-app QR login session. The
// response carries the QR image URL; the server-side polling target stays
// internal — it alone can mint the passToken after the scan lands.
func (s *server) handleXiaomiQRStart(w http.ResponseWriter, r *http.Request) {
	if s.deps.CloudProxy == nil {
		WriteError(w, http.StatusServiceUnavailable, "xiaomi cloud not available")
		return
	}

	var req struct {
		Region string `json:"region,omitempty"`
	}
	if r.Body != nil {
		// Empty body is fine — region defaults server-side; only a malformed
		// non-empty body is rejected.
		body, err := io.ReadAll(io.LimitReader(r.Body, 4<<10))
		if err == nil && len(bytes.TrimSpace(body)) > 0 {
			if err := json.Unmarshal(body, &req); err != nil {
				WriteError(w, http.StatusBadRequest, "invalid request body")
				return
			}
		}
	}

	start, err := s.deps.CloudProxy.StartQRLogin(r.Context(), req.Region)
	if err != nil {
		// 502 not 401 — upstream Xiaomi trouble, the NVR session is fine (#1014).
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("qr login start failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, start)
}

// handleXiaomiQRPoll reports a QR login session's status and answers at
// once: the hold on Xiaomi runs server-side for the whole session. waiting
// / scanned → the frontend polls again; expired → it should offer a fresh
// QR; success → the cloud token is already persisted here.
func (s *server) handleXiaomiQRPoll(w http.ResponseWriter, r *http.Request) {
	if s.deps.CloudProxy == nil {
		WriteError(w, http.StatusServiceUnavailable, "xiaomi cloud not available")
		return
	}

	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		WriteError(w, http.StatusBadRequest, "session_id parameter required")
		return
	}

	poll, err := s.deps.CloudProxy.PollQRLogin(r.Context(), sessionID)
	if err != nil {
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("qr login poll failed: %v", err))
		return
	}

	if poll.Status == QRStatusSuccess && poll.Result != nil {
		s.saveXiaomiToken(poll.Result)
		writeJSON(w, http.StatusOK, map[string]any{
			// Success reads as the SAME vocabulary the other statuses use —
			// the SPA's poll loop matches literally on "success" (the API
			// type documents 'waiting'/'scanned'/'expired'/'success'), and an
			// off-vocabulary value made it miss the login, keep polling the
			// now-deleted session, and flip the UI to "expired" right after a
			// fully successful scan.
			"status":  QRStatusSuccess,
			"user_id": poll.Result.UserID,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"status": poll.Status})
}

// handleXiaomiQRImage streams the QR login image for a live session. The QR
// URL points at account.xiaomi.com, which the SPA's CSP (img-src 'self')
// blocks in the browser — the bytes must flow same-origin. The URL is
// resolved server-side from the session, so the query carries only the
// random session id (no redirect/SSRf surface). <img> tags cannot set the
// Authorization header, so this endpoint honors the same ?token= query the
// auth middleware already accepts for WS/stream URLs.
func (s *server) handleXiaomiQRImage(w http.ResponseWriter, r *http.Request) {
	if s.deps.CloudProxy == nil {
		WriteError(w, http.StatusServiceUnavailable, "xiaomi cloud not available")
		return
	}

	sessionID := r.URL.Query().Get("session_id")
	if sessionID == "" {
		WriteError(w, http.StatusBadRequest, "session_id parameter required")
		return
	}

	png, err := s.deps.CloudProxy.QRLoginImage(r.Context(), sessionID)
	if err != nil {
		if errors.Is(err, xiaomi.ErrQRSessionUnknown) {
			// Unknown/expired session: 404, not 401/502 — the NVR session is
			// fine and the poll loop reports expiry through its own status.
			WriteError(w, http.StatusNotFound, "qr login session not found or expired")
			return
		}
		WriteError(w, http.StatusBadGateway, fmt.Sprintf("qr image fetch failed: %v", err))
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(png)
}

// saveXiaomiToken persists auth result to config file.
func (s *server) saveXiaomiToken(result *CloudAuthResult) {
	if s.deps.Config == nil || result == nil {
		return
	}
	s.deps.Config.Xiaomi.UserID = result.UserID
	s.deps.Config.Xiaomi.Token = result.PassToken
	s.deps.Config.Xiaomi.Region = result.Region
	if err := config.Save(s.deps.ConfigPath, s.deps.Config); err != nil {
		logger.Warn("failed to save xiaomi config", "error", err)
	}

	// Also push to the cloud proxy so it has the latest credentials
	if s.deps.CloudProxy != nil {
		_ = s.deps.CloudProxy.SetCloudConfig(context.Background(), result.UserID, result.PassToken, result.Region)
	}
}

// verificationToResponse converts a CloudVerificationRequired to an API response map.
func verificationToResponse(v *CloudVerificationRequired) map[string]any {
	resp := map[string]any{
		"status": "verification_required",
	}
	if len(v.Captcha) > 0 {
		resp["captcha"] = base64.StdEncoding.EncodeToString(v.Captcha)
	}
	if v.VerifyPhone != "" {
		resp["verify_phone"] = v.VerifyPhone
	}
	if v.VerifyEmail != "" {
		resp["verify_email"] = v.VerifyEmail
	}
	if v.CaptchaSessionID != "" {
		resp["session_id"] = v.CaptchaSessionID
	}
	return resp
}

// registerXiaomiRoutes registers Xiaomi cloud auth, device discovery, and
// two-way audio upstream WebSocket routes.

// extractDIDFromURL parses the DID from a xiaomi:// URL (moved with the
// xiaomi domain from the api root).
func extractDIDFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Host
}

// strPtr returns a pointer to the given string.
func strPtr(s string) *string {
	return &s
}
