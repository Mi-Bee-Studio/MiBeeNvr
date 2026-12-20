package camerasapi

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/xiaomi"
)

// LocalXiaomiAuth implements CloudAuthProxy by calling the internal xiaomi package directly.
type LocalXiaomiAuth struct {
	cfg *config.Config
}

// NewLocalXiaomiAuth creates a LocalXiaomiAuth and initializes cloud config.
// The config pointer is kept so auth results can update it in-place.
func NewLocalXiaomiAuth(cfg *config.Config) *LocalXiaomiAuth {
	// Cloud config is needed for MISS URL resolution.
	xiaomi.SetCloudConfig(cfg.Xiaomi)
	return &LocalXiaomiAuth{cfg: cfg}
}

// SetCloudConfig pushes credentials to the xiaomi package's cloud state.
func (a *LocalXiaomiAuth) SetCloudConfig(_ context.Context, userID, token, region string) error {
	xiaomi.SetCloudConfig(config.XiaomiConfig{
		UserID: userID,
		Token:  token,
		Region: region,
	})
	return nil
}

// SignIn calls the xiaomi cloud sign-in flow.
func (a *LocalXiaomiAuth) SignIn(_ context.Context, username, password, region string) (*CloudAuthResult, *CloudVerificationRequired, error) {
	session, captchaSessionID, err := xiaomi.SignInWithCaptcha(username, password, region)
	if err != nil {
		var loginErr *xiaomi.LoginError
		if isLoginErr(err, &loginErr) {
			return nil, loginErrToVerification(loginErr, captchaSessionID), nil
		}
		return nil, nil, err
	}
	return sessionToResult(session), nil, nil
}

// SubmitCaptcha submits a captcha code for a pending auth session.
func (a *LocalXiaomiAuth) SubmitCaptcha(_ context.Context, sessionID, captchaCode string) (*CloudAuthResult, *CloudVerificationRequired, error) {
	session, err := xiaomi.LoginWithCaptcha(sessionID, captchaCode)
	if err != nil {
		var captchaErr *xiaomi.CaptchaSessionError
		if isCaptchaErr(err, &captchaErr) {
			return nil, captchaErrToVerification(captchaErr), nil
		}
		return nil, nil, err
	}
	return sessionToResult(session), nil, nil
}

// SubmitVerify submits a 2FA ticket for a pending auth session.
func (a *LocalXiaomiAuth) SubmitVerify(_ context.Context, sessionID, ticket string) (*CloudAuthResult, *CloudVerificationRequired, error) {
	session, err := xiaomi.LoginWithVerify(sessionID, ticket)
	if err != nil {
		var captchaErr *xiaomi.CaptchaSessionError
		if isCaptchaErr(err, &captchaErr) {
			return nil, captchaErrToVerification(captchaErr), nil
		}
		return nil, nil, err
	}
	return sessionToResult(session), nil, nil
}

// ListDevices returns Xiaomi cloud devices filtered to camera models.
func (a *LocalXiaomiAuth) ListDevices(_ context.Context) ([]CloudDeviceInfo, error) {
	session, err := xiaomi.SignInWithToken(a.cfg.Xiaomi.UserID, a.cfg.Xiaomi.Token, a.cfg.Xiaomi.Region)
	if err != nil {
		return nil, err
	}

	devices, err := xiaomi.GetDeviceList(session)
	if err != nil {
		return nil, err
	}

	// Filter for camera devices only
	cameras := make([]CloudDeviceInfo, 0, len(devices))
	for _, d := range devices {
		if isXiaomiCameraModel(d.Model) {
			cameras = append(cameras, CloudDeviceInfo{
				DID:      d.DID,
				Name:     d.Name,
				Model:    d.Model,
				IP:       d.IP,
				MAC:      d.MAC,
				IsOnline: d.IsOnline,
			})
		}
	}
	return cameras, nil
}

// CheckVendor checks the vendor protocol for a Xiaomi device by DID.
func (a *LocalXiaomiAuth) CheckVendor(_ context.Context, did string) (string, error) {
	if a.cfg == nil {
		return "", fmt.Errorf("xiaomi config not available")
	}
	cloudCfg := xiaomi.XiaomiCloudConfig{
		UserID: a.cfg.Xiaomi.UserID,
		Token:  a.cfg.Xiaomi.Token,
		Region: a.cfg.Xiaomi.Region,
	}
	missURL, _, err := xiaomi.ResolveMISSURL(cloudCfg, did, "")
	if err != nil {
		return "", err
	}
	// Parse the MISS URL to extract the vendor query parameter
	u, err := url.Parse(missURL)
	if err != nil {
		return "", err
	}
	vendor := u.Query().Get("vendor")
	if vendor == "" {
		return "cs2", nil // default to cs2 if vendor not specified
	}
	return vendor, nil
}

// StartQRLogin opens a Mi-Home-app QR login session.
func (a *LocalXiaomiAuth) StartQRLogin(_ context.Context, region string) (*QRLoginStart, error) {
	s, err := xiaomi.StartQRLogin(region)
	if err != nil {
		return nil, err
	}
	return &QRLoginStart{SessionID: s.SessionID, QR: s.QR, ExpiresIn: s.ExpiresIn}, nil
}

// PollQRLogin reports one poll round; success carries the cloud session.
func (a *LocalXiaomiAuth) PollQRLogin(_ context.Context, sessionID string) (*QRLoginPoll, error) {
	r, err := xiaomi.PollQRLogin(sessionID)
	if err != nil {
		return nil, err
	}
	out := &QRLoginPoll{Status: r.Status}
	if r.Session != nil {
		out.Result = sessionToResult(r.Session)
	}
	return out, nil
}

// QRLoginImage fetches the session's QR code image bytes from Xiaomi.
func (a *LocalXiaomiAuth) QRLoginImage(_ context.Context, sessionID string) ([]byte, error) {
	return xiaomi.QRLoginImage(sessionID)
}

// --- helpers ---

func sessionToResult(s *xiaomi.CloudSession) *CloudAuthResult {
	if s == nil {
		return nil
	}
	return &CloudAuthResult{
		UserID:    s.UserID,
		PassToken: s.PassToken,
		Region:    s.Region,
	}
}

func loginErrToVerification(e *xiaomi.LoginError, sessionID string) *CloudVerificationRequired {
	return &CloudVerificationRequired{
		Captcha:          e.Captcha,
		VerifyPhone:      e.VerifyPhone,
		VerifyEmail:      e.VerifyEmail,
		CaptchaSessionID: sessionID,
	}
}

func captchaErrToVerification(e *xiaomi.CaptchaSessionError) *CloudVerificationRequired {
	return &CloudVerificationRequired{
		Captcha:          e.Captcha,
		VerifyPhone:      e.VerifyPhone,
		VerifyEmail:      e.VerifyEmail,
		CaptchaSessionID: e.CaptchaSessionID,
	}
}

func isLoginErr(err error, target **xiaomi.LoginError) bool {
	return errors.As(err, target)
}

func isCaptchaErr(err error, target **xiaomi.CaptchaSessionError) bool {
	return errors.As(err, target)
}

// isXiaomiCameraModel returns true if the model string looks like a Xiaomi camera.
// Uses Contains matching like go2rtc: .camera., .cateye., .feeder.
func isXiaomiCameraModel(model string) bool {
	return strings.Contains(model, ".camera.") ||
		strings.Contains(model, ".cateye.") ||
		strings.Contains(model, ".feeder.")
}
