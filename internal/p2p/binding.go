package p2p

// binding.go — #178 NVR-side QR binding payload + device access token mint.
//
// The NVR Web UI (admin) displays a QR code encoding mibee://bind?v=1&...,
// signed with the device Ed25519 key. The App scans it and calls the platform
// (/api/enrollment/binding/verify then /api/enrollment/qr-bind) to bind its
// account to the NVR-local account that generated the QR. The platform
// verifies this signature against the device pubkey.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	bindingQRScheme      = "mibee"
	bindingQRHost        = "bind"
	bindingQRVersion     = "1"
	bindingQRSignPrefix  = "mibee-bind-qr:v1"
	bindingQRDefaultTTL  = 5 * time.Minute
	bindingQRMaxLifetime = 24 * time.Hour
	reEnrollSignPrefix   = "mibee-re-enroll:v1"
)

// BindingQRPayload mirrors the platform's BindQRPayload.
type BindingQRPayload struct {
	Version    string
	DeviceID   string
	ProductID  string
	NvrAccount string
	ExpiresAt  int64
	Nonce      string
	Pubkey     []byte
	Signature  []byte
	Raw        string
}

// SigningMessage returns the canonical bytes signed by the device key.
func (p *BindingQRPayload) SigningMessage() []byte {
	return []byte(fmt.Sprintf("%s:%s:%s:%s:%d:%s:%s",
		bindingQRSignPrefix, p.ProductID, p.DeviceID, p.NvrAccount,
		p.ExpiresAt, p.Nonce, base64.RawURLEncoding.EncodeToString(p.Pubkey)))
}

// Verify checks the Ed25519 signature with the embedded public key.
func (p *BindingQRPayload) Verify() bool {
	if len(p.Pubkey) != ed25519.PublicKeySize || len(p.Signature) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(p.Pubkey), p.SigningMessage(), p.Signature)
}

// String renders the scannable mibee://bind?... URI.
func (p *BindingQRPayload) String() string {
	q := url.Values{}
	q.Set("v", p.Version)
	q.Set("d", p.DeviceID)
	q.Set("p", p.ProductID)
	q.Set("u", p.NvrAccount)
	q.Set("e", strconv.FormatInt(p.ExpiresAt, 10))
	q.Set("n", p.Nonce)
	q.Set("k", base64.RawURLEncoding.EncodeToString(p.Pubkey))
	q.Set("sig", base64.RawURLEncoding.EncodeToString(p.Signature))
	return "mibee://bind?" + q.Encode()
}

// ParseBindingQRPayload parses a payload URI (used by tests and diagnostics).
func ParseBindingQRPayload(raw string) (*BindingQRPayload, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != bindingQRScheme || u.Host != bindingQRHost {
		return nil, fmt.Errorf("invalid binding QR scheme")
	}
	q := u.Query()
	p := &BindingQRPayload{
		Version: q.Get("v"), DeviceID: q.Get("d"), ProductID: q.Get("p"),
		NvrAccount: q.Get("u"), Nonce: q.Get("n"), Raw: raw,
	}
	if p.Version != bindingQRVersion || p.DeviceID == "" || p.ProductID == "" ||
		p.NvrAccount == "" || p.Nonce == "" {
		return nil, fmt.Errorf("missing binding QR fields")
	}
	exp, expErr := strconv.ParseInt(q.Get("e"), 10, 64)
	if expErr != nil || exp <= 0 {
		return nil, fmt.Errorf("invalid binding QR expiry")
	}
	p.ExpiresAt = exp
	pub, pubErr := base64.RawURLEncoding.DecodeString(q.Get("k"))
	if pubErr != nil || len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid binding QR pubkey")
	}
	sig, sigErr := base64.RawURLEncoding.DecodeString(q.Get("sig"))
	if sigErr != nil || len(sig) != ed25519.SignatureSize {
		return nil, fmt.Errorf("invalid binding QR signature")
	}
	p.Pubkey, p.Signature = pub, sig
	if !p.Verify() {
		return nil, fmt.Errorf("binding QR signature invalid")
	}
	return p, nil
}

// LoadDeviceKey loads (or creates) the persistent device Ed25519 key.
func LoadDeviceKey(keyPath string) (ed25519.PrivateKey, error) {
	return LoadOrCreateDeviceKey(keyPath)
}

// StableDeviceID returns preferred when set; otherwise a key-derived stable
// "nvr-<6hex>" id so an un-enrolled NVR shows a persistent binding identity
// across restarts.
func StableDeviceID(preferred string, priv ed25519.PrivateKey) string {
	if s := strings.TrimSpace(preferred); s != "" {
		return s
	}
	pub := priv.Public().(ed25519.PublicKey)
	sum := sha256.Sum256(pub)
	return "nvr-" + hex.EncodeToString(sum[:3])
}

// BuildBindingQR signs a fresh QR payload for (device, NVR local account).
func BuildBindingQR(priv ed25519.PrivateKey, productID, deviceID, nvrAccount string,
	ttl time.Duration,
) (string, int64, error) {
	if ttl <= 0 || ttl > bindingQRMaxLifetime {
		ttl = bindingQRDefaultTTL
	}
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return "", 0, fmt.Errorf("binding qr nonce: %w", err)
	}
	exp := time.Now().Add(ttl).Unix()
	p := &BindingQRPayload{
		Version: bindingQRVersion, DeviceID: deviceID, ProductID: productID,
		NvrAccount: nvrAccount, ExpiresAt: exp, Nonce: hex.EncodeToString(nonceBytes),
		Pubkey: append([]byte(nil), priv.Public().(ed25519.PublicKey)...),
	}
	p.Signature = ed25519.Sign(priv, p.SigningMessage())
	return p.String(), exp, nil
}

// MintDeviceAccessToken exchanges the device Ed25519 identity for a short-lived
// device access JWT via the existing re-enroll challenge flow. The NVR backend
// uses it to read its bindings and to unbind on the platform when the admin
// clicks unbind in the Web UI (#178).
func MintDeviceAccessToken(ctx context.Context, baseURL, productID, deviceID, keyPath string) (string, error) {
	token, _, err := MintDeviceAccessTokenWithExpiry(ctx, baseURL, productID, deviceID, keyPath)
	return token, err
}

// MintDeviceAccessTokenWithExpiry is MintDeviceAccessToken plus the token
// expiry advertised by the platform (expires_in seconds; default 15 minutes
// when omitted). Callers cache the token until expiry instead of re-running
// the rate-limited re-enroll flow on every poll.
func MintDeviceAccessTokenWithExpiry(
	ctx context.Context, baseURL, productID, deviceID, keyPath string,
) (string, time.Time, error) {
	base := strings.TrimRight(baseURL, "/")
	if base == "" {
		return "", time.Time{}, fmt.Errorf("platform base URL empty")
	}
	priv, err := LoadOrCreateDeviceKey(keyPath)
	if err != nil {
		return "", time.Time{}, err
	}
	client := &http.Client{Timeout: 15 * time.Second}

	var initResp struct {
		Challenge string `json:"challenge"`
	}
	if err := postJSON(ctx, client, base+"/device/re-enroll/init",
		map[string]string{"product_id": productID, "device_id": deviceID},
		&initResp, nil, nil); err != nil {
		return "", time.Time{}, fmt.Errorf("re-enroll init: %w", err)
	}
	if initResp.Challenge == "" {
		return "", time.Time{}, fmt.Errorf("empty re-enroll challenge")
	}
	message := reEnrollSignPrefix + ":" + productID + ":" + deviceID + ":" + initResp.Challenge
	sig := ed25519.Sign(priv, []byte(message))

	var tokenResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := postJSON(ctx, client, base+"/device/re-enroll", map[string]string{
		"product_id": productID, "device_id": deviceID,
		"challenge": initResp.Challenge,
		"signature": base64.StdEncoding.EncodeToString(sig),
	}, &tokenResp, nil, nil); err != nil {
		return "", time.Time{}, fmt.Errorf("re-enroll token: %w", err)
	}
	if tokenResp.AccessToken == "" {
		return "", time.Time{}, fmt.Errorf("re-enroll returned no token")
	}
	ttl := time.Duration(tokenResp.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	return tokenResp.AccessToken, time.Now().Add(ttl), nil
}
