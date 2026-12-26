// SPDX-License-Identifier: MIT
//
// Xiaomi cloud authentication adapted from go2rtc (https://github.com/AlexxIT/go2rtc)
// Copyright (c) go2rtc contributors
// Licensed under the MIT License.

package xiaomi

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/slogx"
)

// cloudResponseCap bounds Xiaomi cloud HTTP responses (peer-controlled size).
const cloudResponseCap = 2 << 20

var cloudLogger = slogx.Component("xiaomi-cloud")

// pendingClouds stores Cloud objects that are awaiting captcha/verify continuation.
var (
	pendingClouds   = make(map[string]*Cloud)
	pendingCloudsMu sync.Mutex
)

func storePendingCloud(c *Cloud) string {
	id := randString(16)
	pendingCloudsMu.Lock()
	pendingClouds[id] = c
	pendingCloudsMu.Unlock()
	return id
}

func loadPendingCloud(id string) *Cloud {
	pendingCloudsMu.Lock()
	defer pendingCloudsMu.Unlock()
	return pendingClouds[id]
}

func deletePendingCloud(id string) {
	pendingCloudsMu.Lock()
	defer pendingCloudsMu.Unlock()
	delete(pendingClouds, id)
}

// CloudSession holds authenticated Xiaomi cloud session data.
type CloudSession struct {
	UserID       string `json:"user_id"`
	PassToken    string `json:"pass_token"`
	ServiceToken string `json:"service_token"`
	Region       string `json:"region"`

	client    *http.Client
	ssecurity []byte
	cookies   string
}

// CloudDevice represents a Xiaomi IoT device from the cloud API.
type CloudDevice struct {
	DID      string `json:"did"`
	Name     string `json:"name"`
	Model    string `json:"model"`
	IP       string `json:"localip"`
	MAC      string `json:"mac"`
	IsOnline bool   `json:"isOnline"`
}

// LoginError is returned when the login flow requires user interaction
// (captcha or two-factor verification).
type LoginError struct {
	Captcha     []byte `json:"captcha,omitempty"`
	VerifyPhone string `json:"verify_phone,omitempty"`
	VerifyEmail string `json:"verify_email,omitempty"`
}

func (e *LoginError) Error() string {
	switch {
	case len(e.Captcha) > 0:
		return "xiaomi: captcha required"
	case e.VerifyPhone != "":
		return "xiaomi: verification required for " + e.VerifyPhone
	case e.VerifyEmail != "":
		return "xiaomi: verification required for " + e.VerifyEmail
	}
	return "xiaomi: login error"
}

// AuthRequest is the request body for the /api/xiaomi/auth endpoint.
type AuthRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Region   string `json:"region,omitempty"`
}

// SignInWithCaptcha handles the initial sign-in that may require captcha.
// Returns (session, captchaSessionID, error). If captchaSessionID != "", captcha/2FA is required.
func SignInWithCaptcha(username, password, region string) (session *CloudSession, captchaSessionID string, err error) {
	if username == "" || password == "" {
		return nil, "", errors.New("xiaomi: username and password are required")
	}
	if region == "" {
		region = "cn"
	}

	c := &Cloud{
		client: &http.Client{Timeout: 15 * time.Second},
		sid:    "xiaomiio",
		region: region,
	}

	if err := c.Login(username, password); err != nil {
		var loginErr *LoginError
		if errors.As(err, &loginErr) {
			sid := storePendingCloud(c)
			return nil, sid, loginErr
		}
		return nil, "", err
	}

	userID, passToken := c.UserToken()
	return &CloudSession{
		UserID:    userID,
		PassToken: passToken,
		Region:    region,
		client:    c.client,
		ssecurity: c.ssecurity,
		cookies:   c.cookies,
	}, "", nil
}

// SignInWithToken re-authenticates using a stored passToken.

// sessionCacheTTL is how long a cached cloud session is considered fresh.
// Ported from go2rtc's pattern of caching LoginWithToken sessions.
const sessionCacheTTL = 30 * time.Minute

type cachedSession struct {
	session  *CloudSession
	cachedAt time.Time
}

var (
	sessionCacheMu sync.Mutex
	sessionCache   = make(map[string]*cachedSession) // key: userID+"|"+region
)

func SignInWithToken(userID, passToken, region string) (*CloudSession, error) {
	if userID == "" || passToken == "" {
		return nil, errors.New("xiaomi: user_id and token are required")
	}
	if region == "" {
		region = "cn"
	}
	// Check session cache first to avoid redundant cloud auth on reconnects.
	if cached := getCachedSession(userID, region); cached != nil {
		return cached, nil
	}

	c := &Cloud{
		client: &http.Client{Timeout: 15 * time.Second},
		sid:    "xiaomiio",
		region: region,
	}

	if err := c.LoginWithToken(userID, passToken); err != nil {
		return nil, err
	}
	actualUserID, actualPassToken := c.UserToken()
	session := &CloudSession{
		UserID:    actualUserID,
		PassToken: actualPassToken,
		Region:    region,
		client:    c.client,
		ssecurity: c.ssecurity,
		cookies:   c.cookies,
	}

	// Cache the session for future reconnects.
	putCachedSession(actualUserID, region, session)
	return session, nil
}

func getCachedSession(userID, region string) *CloudSession {
	sessionCacheMu.Lock()
	defer sessionCacheMu.Unlock()
	if c := sessionCache[userID+"|"+region]; c != nil && time.Since(c.cachedAt) < sessionCacheTTL {
		return c.session
	}
	return nil
}

func putCachedSession(userID, region string, session *CloudSession) {
	sessionCacheMu.Lock()
	defer sessionCacheMu.Unlock()
	sessionCache[userID+"|"+region] = &cachedSession{session: session, cachedAt: time.Now()}
}

// CaptchaSessionError wraps a LoginError with a new session ID for continued flow.
type CaptchaSessionError struct {
	*LoginError
	CaptchaSessionID string
}

func (e *CaptchaSessionError) Error() string {
	return e.LoginError.Error()
}

func (e *CaptchaSessionError) Unwrap() error {
	return e.LoginError
}

// LoginWithCaptcha submits a captcha code to continue the login flow.
func LoginWithCaptcha(cloudID, captchaCode string) (*CloudSession, error) {
	c := loadPendingCloud(cloudID)
	if c == nil {
		return nil, errors.New("xiaomi: invalid or expired captcha session")
	}
	defer deletePendingCloud(cloudID)

	if err := c.loginWithCaptcha(captchaCode); err != nil {
		var loginErr *LoginError
		if errors.As(err, &loginErr) {
			newID := storePendingCloud(c)
			return nil, &CaptchaSessionError{
				LoginError:       loginErr,
				CaptchaSessionID: newID,
			}
		}
		return nil, err
	}

	userID, passToken := c.UserToken()
	return &CloudSession{
		UserID:    userID,
		PassToken: passToken,
		Region:    c.region,
		client:    c.client,
		ssecurity: c.ssecurity,
		cookies:   c.cookies,
	}, nil
}

// LoginWithVerify submits a verification ticket (SMS/email code) to continue login.
func LoginWithVerify(cloudID, ticket string) (*CloudSession, error) {
	c := loadPendingCloud(cloudID)
	if c == nil {
		return nil, errors.New("xiaomi: invalid or expired verification session")
	}
	defer deletePendingCloud(cloudID)

	if err := c.loginWithVerify(ticket); err != nil {
		var loginErr *LoginError
		if errors.As(err, &loginErr) {
			newID := storePendingCloud(c)
			return nil, &CaptchaSessionError{
				LoginError:       loginErr,
				CaptchaSessionID: newID,
			}
		}
		return nil, err
	}

	userID, passToken := c.UserToken()
	return &CloudSession{
		UserID:    userID,
		PassToken: passToken,
		Region:    c.region,
		client:    c.client,
		ssecurity: c.ssecurity,
		cookies:   c.cookies,
	}, nil
}

// GetDeviceList fetches the list of devices from the Xiaomi cloud.
func GetDeviceList(session *CloudSession) ([]CloudDevice, error) {
	if session == nil || session.cookies == "" {
		return nil, errors.New("xiaomi: session not authenticated")
	}

	c := &Cloud{
		client:    session.client,
		sid:       "xiaomiio",
		region:    session.Region,
		ssecurity: session.ssecurity,
		cookies:   session.cookies,
		userID:    session.UserID,
	}

	result, err := c.Request(
		getAPIBaseURL(session.Region),
		"/v2/home/device_list_page",
		"{}",
		nil,
	)
	if err != nil {
		return nil, err
	}

	var raw struct {
		List []CloudDevice `json:"list"`
	}
	if err := json.Unmarshal(result, &raw); err != nil {
		return nil, fmt.Errorf("xiaomi: failed to parse device list: %w", err)
	}

	return raw.List, nil
}

// ResolveMISSURL resolves the miss:// P2P URL for a Xiaomi camera. The second
// return value is the camera model: the passed-in model when set, otherwise
// backfilled from the cloud device list (callers can cache it — issue #502:
// production logs showed model="" because nobody persisted the lookup).
func ResolveMISSURL(xiaomiCfg XiaomiCloudConfig, did, model string) (string, string, error) {
	session, err := SignInWithToken(xiaomiCfg.UserID, xiaomiCfg.Token, xiaomiCfg.Region)
	if err != nil {
		return "", model, fmt.Errorf("xiaomi cloud auth: %w", err)
	}

	// Get device LAN IP from cloud device list.
	var deviceIP string
	devices, err := GetDeviceList(session)
	if err != nil {
		cloudLogger.Warn("failed to get device list for IP lookup", "error", err)
	} else {
		for _, d := range devices {
			if d.DID == did {
				deviceIP = d.IP
				if model == "" {
					model = d.Model
				}
				break
			}
		}
	}

	if deviceIP == "" {
		return "", model, fmt.Errorf("xiaomi: device %s has no LAN IP (not on local network or offline)", did)
	}

	// Generate client key pair for key exchange.
	clientPublic, clientPrivate, err := GenerateKey()
	if err != nil {
		return "", model, fmt.Errorf("generate key: %w", err)
	}

	// Call cloud API to get device's public key and authentication sign.
	params := fmt.Sprintf(
		`{"app_pubkey":"%x","did":"%s","support_vendors":"TUTK_CS2_MTP"}`,
		clientPublic, did,
	)

	c := &Cloud{
		client:    session.client,
		sid:       "xiaomiio",
		region:    session.Region,
		ssecurity: session.ssecurity,
		cookies:   session.cookies,
		userID:    session.UserID,
	}

	result, err := c.Request(
		getAPIBaseURL(session.Region),
		"/v2/device/miss_get_vendor",
		params,
		nil,
	)
	if err != nil {
		// Legacy TUTK-only cameras don't support the miss_get_vendor API.
		// Fall back to the devicepass API for these devices.
		if strings.Contains(err.Error(), "no available vendor") {
			cloudLogger.Info("legacy TUTK-only camera detected, using devicepass API",
				"did", did, "model", model)
			missURL, legacyErr := getLegacyURL(c, did, model, deviceIP, clientPublic, clientPrivate)
			return missURL, model, legacyErr
		}
		return "", model, fmt.Errorf("miss_get_vendor API: %w", err)
	}

	var resp struct {
		Vendor struct {
			ID     byte `json:"vendor"`
			Params struct {
				UID string `json:"p2p_id"`
			} `json:"vendor_params"`
		} `json:"vendor"`
		PublicKey string `json:"public_key"`
		Sign      string `json:"sign"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return "", model, fmt.Errorf("parse miss_get_vendor response: %w", err)
	}

	// Map vendor ID to name (go2rtc v1.11.0 parity: 1=tutk, 3=agora,
	// 4=cs2, 6=mtp, unknown = numeric string). Never mislabel an unsupported
	// vendor as CS2 — that only produces an opaque CS2 handshake timeout.
	vendorName := VendorName(resp.Vendor.ID)

	// Build MISS URL with device LAN IP as host (CS2 P2P connects directly to this IP).
	missURL := &url.URL{
		Scheme: "miss",
		Host:   deviceIP,
	}
	q := missURL.Query()
	q.Set("vendor", vendorName)
	q.Set("device_public", resp.PublicKey)
	q.Set("client_private", hex.EncodeToString(clientPrivate))
	q.Set("client_public", hex.EncodeToString(clientPublic))
	q.Set("sign", resp.Sign)
	if model != "" {
		q.Set("model", model)
	}
	if vendorName == "tutk" && resp.Vendor.Params.UID != "" {
		q.Set("uid", resp.Vendor.Params.UID)
	}
	if xiaomiCfg.SubDID != "" {
		q.Set("subdid", xiaomiCfg.SubDID)
	}
	missURL.RawQuery = q.Encode()

	cloudLogger.Info("resolved xiaomi MISS URL", "did", did, "ip", deviceIP, "vendor", vendorName, "model", model)

	return missURL.String(), model, nil
}

// getLegacyURL resolves MISS URL for legacy TUTK-only cameras via the /device/devicepass API.
// These cameras do not support the modern miss_get_vendor flow and require an alternative
// endpoint to obtain P2P credentials.
// Ported from go2rtc internal/xiaomi/xiaomi.go:getLegacyURL.
func getLegacyURL(c *Cloud, did, model, deviceIP string, clientPublic, clientPrivate []byte) (string, error) {
	params := fmt.Sprintf(`{"did":"%s","toSignAppData":"%x"}`, did, clientPublic)

	result, err := c.Request(
		getAPIBaseURL(c.region),
		"/device/devicepass",
		params,
		nil,
	)
	if err != nil {
		return "", fmt.Errorf("devicepass API: %w", err)
	}

	var resp struct {
		P2PID     string `json:"p2p_id"`
		Password  string `json:"password"`
		PublicKey string `json:"p2p_dev_public_key"`
		Sign      string `json:"signForAppData"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return "", fmt.Errorf("parse devicepass response: %w", err)
	}

	// Build MISS URL with TUTK vendor.
	missURL := &url.URL{
		Scheme: "miss",
		Host:   deviceIP,
	}
	q := missURL.Query()
	q.Set("vendor", "tutk")
	q.Set("uid", resp.P2PID)
	q.Set("client_public", hex.EncodeToString(clientPublic))
	q.Set("client_private", hex.EncodeToString(clientPrivate))
	q.Set("device_public", resp.PublicKey)
	q.Set("sign", resp.Sign)
	if model != "" {
		q.Set("model", model)
	}
	missURL.RawQuery = q.Encode()

	cloudLogger.Info("resolved legacy TUTK MISS URL", "did", did, "ip", deviceIP, "p2p_id", resp.P2PID, "model", model)
	return missURL.String(), nil
}

// WakeUpCamera sends a wakeup RPC to a battery-powered Xiaomi camera (cateye/doorbell).
// These cameras sleep to conserve power and must be woken before P2P connection.
// Ported from go2rtc internal/xiaomi/xiaomi.go:wakeUpCamera.
func WakeUpCamera(xiaomiCfg XiaomiCloudConfig, did string) error {
	session, err := SignInWithToken(xiaomiCfg.UserID, xiaomiCfg.Token, xiaomiCfg.Region)
	if err != nil {
		return fmt.Errorf("xiaomi cloud auth: %w", err)
	}

	c := &Cloud{
		client:    session.client,
		sid:       "xiaomiio",
		region:    session.Region,
		ssecurity: session.ssecurity,
		cookies:   session.cookies,
		userID:    session.UserID,
	}

	params := `{"id":1,"method":"wakeup","params":{"video":"1"}}`
	_, err = c.Request(getAPIBaseURL(session.Region), "/home/rpc/"+did, params, nil)
	return err
}

// VendorName maps the numeric transport ID returned by /v2/device/miss_get_vendor
// to its protocol name, matching go2rtc internal/xiaomi/xiaomi.go:getVendorName.
func VendorName(id byte) string {
	switch id {
	case 1:
		return "tutk"
	case 3:
		return "agora"
	case 4:
		return "cs2"
	case 6:
		return "mtp"
	}
	return strconv.Itoa(int(id))
}

// VendorSupported reports whether MiBeeNvr implements the named P2P transport.
// Upstream go2rtc v1.11.0 only implements cs2 and tutk (it names mtp/agora
// but has no transport for them).
func VendorSupported(vendor string) bool {
	return vendor == "cs2" || vendor == "tutk"
}

func xiaomiVendorName(id byte) string     { return VendorName(id) }
func xiaomiVendorSupported(v string) bool { return VendorSupported(v) }

// --- Internal cloud client ---

type Cloud struct {
	client *http.Client
	sid    string
	region string

	cookies   string
	ssecurity []byte

	userID    string
	passToken string

	auth map[string]string

	// serviceTokenSeen records that the last auth exchange actually handed
	// out a serviceToken cookie — finishAuth walks redirect chains and does
	// not fail on its own when the chain ends without one.
	serviceTokenSeen bool
}

// hasServiceToken reports whether the last auth exchange produced a
// serviceToken — the marker of a completed Xiaomi cloud login.
func (c *Cloud) hasServiceToken() bool {
	return c.serviceTokenSeen
}

func (c *Cloud) Login(username, password string) error {
	res, err := c.client.Get("https://account.xiaomi.com/pass/serviceLogin?_json=true&sid=" + c.sid)
	if err != nil {
		return fmt.Errorf("xiaomi: login step 1: %w", err)
	}
	defer res.Body.Close()

	var v1 struct {
		Qs       string `json:"qs"`
		Sign     string `json:"_sign"`
		Sid      string `json:"sid"`
		Callback string `json:"callback"`
	}
	if _, err = readLoginResponse(res.Body, &v1); err != nil {
		return err
	}

	hash := fmt.Sprintf("%X", md5.Sum([]byte(password)))

	form := url.Values{
		"_json":    {"true"},
		"hash":     {hash},
		"sid":      {v1.Sid},
		"callback": {v1.Callback},
		"_sign":    {v1.Sign},
		"qs":       {v1.Qs},
		"user":     {username},
	}
	cookies := "deviceId=" + randString(16)

	req := cloudRequest{
		Method:     "POST",
		URL:        "https://account.xiaomi.com/pass/serviceLoginAuth2",
		Body:       form,
		RawCookies: cookies,
	}.Encode()

	res, err = c.client.Do(req)
	if err != nil {
		return fmt.Errorf("xiaomi: login step 2: %w", err)
	}

	var v2 struct {
		Ssecurity       []byte `json:"ssecurity"`
		PassToken       string `json:"passToken"`
		Location        string `json:"location"`
		CaptchaURL      string `json:"captchaURL"`
		NotificationURL string `json:"notificationUrl"`
	}
	body, err := readLoginResponse(res.Body, &v2)
	if err != nil {
		return err
	}

	// save auth for two-step verification
	c.auth = map[string]string{
		"username": username,
		"password": password,
	}

	if v2.CaptchaURL != "" {
		return c.getCaptcha(v2.CaptchaURL)
	}

	if v2.NotificationURL != "" {
		return c.authStart(v2.NotificationURL)
	}

	if v2.Location == "" {
		return fmt.Errorf("xiaomi: login failed: %s", body)
	}

	c.auth = nil
	c.ssecurity = v2.Ssecurity
	c.passToken = v2.PassToken

	if err := c.finishAuth(v2.Location, true); err != nil {
		// Verification can return passToken without a serviceToken; retry the
		// token exchange once (go2rtc 485b8cd).
		if errors.Is(err, errMissingServiceToken) && c.userID != "" && c.passToken != "" {
			return c.LoginWithToken(c.userID, c.passToken)
		}
		return err
	}
	return nil
}

func (c *Cloud) LoginWithToken(userID, passToken string) error {
	req, err := http.NewRequest(http.MethodGet, "https://account.xiaomi.com/pass/serviceLogin?_json=true&sid="+c.sid, nil)
	if err != nil {
		return err
	}

	req.Header.Set("Cookie", fmt.Sprintf("userId=%s; passToken=%s", userID, passToken))

	res, err := c.client.Do(req)
	if err != nil {
		return err
	}

	var v1 struct {
		Ssecurity []byte `json:"ssecurity"`
		PassToken string `json:"passToken"`
		Location  string `json:"location"`
	}
	if _, err = readLoginResponse(res.Body, &v1); err != nil {
		return err
	}

	if v1.Location == "" {
		body, _ := readLoginResponse(res.Body, &v1)
		return fmt.Errorf("xiaomi: %s", body)
	}

	c.userID = userID
	c.ssecurity = v1.Ssecurity
	c.passToken = passToken
	// Xiaomi may not return a new passToken; keep the existing one.
	if v1.PassToken != "" {
		c.passToken = v1.PassToken
	}

	return c.finishAuth(v1.Location, true)
}

func (c *Cloud) UserToken() (string, string) {
	return c.userID, c.passToken
}

func (c *Cloud) Request(baseURL, apiURL, params string, headers map[string]string) ([]byte, error) {
	form := url.Values{"data": {params}}

	nonce := genNonce()
	signedNonce := genSignedNonce(c.ssecurity, nonce)

	// 1. gen hash for data param
	form.Set("rc4_hash__", genSignature64("POST", apiURL, form, signedNonce))

	// 2. encrypt data and hash params
	for _, v := range form {
		ciphertext, err := crypt(signedNonce, []byte(v[0]))
		if err != nil {
			return nil, err
		}
		v[0] = base64.StdEncoding.EncodeToString(ciphertext)
	}

	// 3. add signature for encrypted data and hash params
	form.Set("signature", genSignature64("POST", apiURL, form, signedNonce))

	// 4. add nonce
	form.Set("_nonce", base64.StdEncoding.EncodeToString(nonce))

	req, err := http.NewRequest(http.MethodPost, baseURL+apiURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Cookie", c.cookies)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	for k, v := range headers {
		req.Header.Set(k, v)
	}

	res, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return nil, errors.New(res.Status)
	}

	// Bounded read: the response size is peer-controlled (login service).
	body, err := io.ReadAll(io.LimitReader(res.Body, cloudResponseCap+1))
	if err != nil {
		return nil, err
	}
	if len(body) > cloudResponseCap {
		return nil, fmt.Errorf("login response exceeds %d bytes", cloudResponseCap)
	}

	ciphertext, err := base64.StdEncoding.DecodeString(string(body))
	if err != nil {
		return nil, err
	}

	plaintext, err := crypt(signedNonce, ciphertext)
	if err != nil {
		return nil, err
	}

	var res1 struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Result  json.RawMessage `json:"result"`
	}
	if err = json.Unmarshal(plaintext, &res1); err != nil {
		return nil, err
	}

	if res1.Code != 0 {
		return nil, errors.New("xiaomi: " + res1.Message)
	}

	return res1.Result, nil
}

func (c *Cloud) getCaptcha(captchaURL string) error {
	res, err := c.client.Get("https://account.xiaomi.com" + captchaURL)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	// Bounded read: the response size is peer-controlled (captcha endpoint).
	body, err := io.ReadAll(io.LimitReader(res.Body, cloudResponseCap+1))
	if err != nil {
		return err
	}
	if len(body) > cloudResponseCap {
		return fmt.Errorf("captcha response exceeds %d bytes", cloudResponseCap)
	}

	c.auth["ick"] = findCookie(res, "ick")

	return &LoginError{
		Captcha: body,
	}
}

func validAuthFlag(flag string) bool {
	return flag == "4" || flag == "8" // phone / email
}

func (c *Cloud) authStart(notificationURL string) error {
	rawURL := strings.Replace(notificationURL, "/fe/service/identity/authStart", "/identity/list", 1)

	res, err := c.client.Get(rawURL)
	if err != nil {
		return err
	}

	var v1 struct {
		Code int `json:"code"`
		Flag int `json:"flag"`
	}
	if _, err = readLoginResponse(res.Body, &v1); err != nil {
		return err
	}

	if !validAuthFlag(strconv.Itoa(v1.Flag)) {
		return fmt.Errorf("xiaomi: unsupported verification flag %d", v1.Flag)
	}
	c.auth["flag"] = strconv.Itoa(v1.Flag)
	c.auth["identity_session"] = findCookie(res, "identity_session")

	return c.sendTicket()
}

func (c *Cloud) verifyName() string {
	switch c.auth["flag"] {
	case "4":
		return "Phone"
	case "8":
		return "Email"
	}
	return ""
}

func (c *Cloud) sendTicket() error {
	name := c.verifyName()
	cookies := "identity_session=" + c.auth["identity_session"]

	req := cloudRequest{
		URL:        "https://account.xiaomi.com/identity/auth/verify" + name,
		RawParams:  "_flag=" + c.auth["flag"] + "&_json=true",
		RawCookies: cookies,
	}.Encode()

	res, err := c.client.Do(req)
	if err != nil {
		return err
	}

	var v1 struct {
		Code        int    `json:"code"`
		MaskedPhone string `json:"maskedPhone"`
		MaskedEmail string `json:"maskedEmail"`
	}
	if _, err = readLoginResponse(res.Body, &v1); err != nil {
		return err
	}

	captCode := c.auth["captcha_code"]
	if captCode != "" {
		cookies += "; ick=" + c.auth["ick"]
	}

	form := url.Values{
		"_json": {"true"},
		"icode": {captCode},
		"retry": {"0"},
	}

	req2 := cloudRequest{
		Method:     "POST",
		URL:        "https://account.xiaomi.com/identity/auth/send" + name + "Ticket",
		Body:       form,
		RawCookies: cookies,
	}.Encode()

	res, err = c.client.Do(req2)
	if err != nil {
		return err
	}

	var v2 struct {
		Code       int    `json:"code"`
		CaptchaURL string `json:"captchaURL"`
	}
	body, err := readLoginResponse(res.Body, &v2)
	if err != nil {
		return err
	}

	if v2.CaptchaURL != "" {
		return c.getCaptcha(v2.CaptchaURL)
	}

	if v2.Code != 0 {
		return fmt.Errorf("xiaomi: %s", body)
	}

	return &LoginError{
		VerifyPhone: v1.MaskedPhone,
		VerifyEmail: v1.MaskedEmail,
	}
}

var errMissingServiceToken = errors.New("xiaomi: missing serviceToken")

// finishAuth walks the redirect chain collecting Xiaomi session cookies.
// It follows a confirmation page's skipUrl at most once and refuses to
// declare success unless userId/passToken/serviceToken/ssecurity are present
// (go2rtc 485b8cd, #2450/#2582).
func (c *Cloud) finishAuth(location string, followSkip bool) error {
	res, err := c.client.Get(location)
	if err != nil {
		return err
	}
	res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("xiaomi: %s", res.Status)
	}

	final := res.Request.URL
	var cUserID, serviceToken string

	for res != nil {
		for _, cookie := range res.Cookies() {
			switch cookie.Name {
			case "userId":
				c.userID = cookie.Value
			case "cUserId":
				cUserID = cookie.Value
			case "serviceToken":
				serviceToken = cookie.Value
			case "passToken":
				c.passToken = cookie.Value
			}
		}

		if s := res.Header.Get("Extension-Pragma"); s != "" {
			var v1 struct {
				Ssecurity []byte `json:"ssecurity"`
			}
			if err = json.Unmarshal([]byte(s), &v1); err != nil {
				return err
			}
			c.ssecurity = v1.Ssecurity
		}

		res = res.Request.Response
	}

	// Xiaomi may stop on a confirmation page with a skipUrl. Follow it once,
	// after collecting credentials from the redirect chain.
	if skipURL := final.Query().Get("skipUrl"); followSkip && skipURL != "" {
		u, err := final.Parse(skipURL)
		if err != nil {
			return err
		}
		return c.finishAuth(u.String(), false)
	}

	if c.userID == "" || c.passToken == "" {
		return errors.New("xiaomi: missing userId or passToken")
	}
	if serviceToken == "" {
		c.serviceTokenSeen = false
		return errMissingServiceToken
	}
	if len(c.ssecurity) == 0 {
		return errors.New("xiaomi: missing ssecurity")
	}

	c.cookies = fmt.Sprintf("userId=%s; cUserId=%s; serviceToken=%s", c.userID, cUserID, serviceToken)
	c.serviceTokenSeen = true
	c.auth = nil
	return nil
}

func (c *Cloud) loginWithCaptcha(captcha string) error {
	if c.auth == nil || c.auth["ick"] == "" {
		return errors.New("xiaomi: no pending captcha session")
	}

	c.auth["captcha_code"] = captcha

	// check if captcha after verify (2FA flow)
	if c.auth["flag"] != "" {
		return c.sendTicket()
	}

	return c.Login(c.auth["username"], c.auth["password"])
}

func (c *Cloud) loginWithVerify(ticket string) error {
	if c.auth == nil || c.auth["flag"] == "" {
		return errors.New("xiaomi: no pending verification session")
	}

	req := cloudRequest{
		Method:    "POST",
		URL:       "https://account.xiaomi.com/identity/auth/verify" + c.verifyName(),
		RawParams: "_flag=" + c.auth["flag"] + "&ticket=" + url.QueryEscape(ticket) + "&trust=false&_json=true",

		RawCookies: "identity_session=" + c.auth["identity_session"],
	}.Encode()

	res, err := c.client.Do(req)
	if err != nil {
		return err
	}

	var v1 struct {
		Location string `json:"location"`
	}
	body, err := readLoginResponse(res.Body, &v1)
	if err != nil {
		return err
	}
	if v1.Location == "" {
		return fmt.Errorf("xiaomi: verification failed: %s", body)
	}

	return c.finishAuth(v1.Location, true)
}

// --- Internal helpers ---
