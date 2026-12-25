// SPDX-License-Identifier: MIT
//
// Xiaomi cloud camera event list (RC4 encrypted GET) and encrypted event
// thumbnail (AES-128-CBC), based on the MIT-licensed go2rtc-xiaomi-control
// community patch. No Xiaomi proprietary SDK is used.

package xiaomi

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const cloudEventResponseCap = 2 << 20

func cameraEventBaseURL(region string) string {
	host := "business.smartcamera.api.io.mi.com"
	if region != "" && region != "cn" {
		host = region + "." + host
	}
	return "https://" + host
}

func processorBaseURL(region string) string {
	host := "processor.smartcamera.api.io.mi.com"
	if region != "" && region != "cn" {
		host = region + "." + host
	}
	return "https://" + host
}

// encryptQuery signs and RC4-encrypts GET parameters for Xiaomi camera APIs.
func (c *Cloud) encryptQuery(apiURL, params string) (url.Values, []byte, error) {
	query := url.Values{"data": {params}}
	nonce := genNonce()
	signedNonce := genSignedNonce(c.ssecurity, nonce)

	query.Set("rc4_hash__", genSignature64("GET", apiURL, query, signedNonce))
	for _, v := range query {
		ciphertext, err := crypt(signedNonce, []byte(v[0]))
		if err != nil {
			return nil, nil, err
		}
		v[0] = base64.StdEncoding.EncodeToString(ciphertext)
	}
	query.Set("signature", genSignature64("GET", apiURL, query, signedNonce))
	query.Set("_nonce", base64.StdEncoding.EncodeToString(nonce))
	return query, signedNonce, nil
}

// RequestGet calls a Xiaomi camera API that uses RC4-encrypted GET parameters
// and returns the RC4-decrypted response body.
func (c *Cloud) RequestGet(baseURL, apiURL, params string) ([]byte, error) {
	query, signedNonce, err := c.encryptQuery(apiURL, params)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, baseURL+apiURL+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cookie", c.cookies)
	req.Header.Set("MIOT-ENCRYPT-ALGORITHM", "ENCRYPT-RC4")
	req.Header.Set("Accept-Encoding", "identity")

	res, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, cloudEventResponseCap))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("xiaomi: %s %s", res.Status, shortCloudBody(body))
	}
	ciphertext, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(body)))
	if err != nil {
		return nil, fmt.Errorf("xiaomi: %s", shortCloudBody(body))
	}
	return crypt(signedNonce, ciphertext)
}

// RequestEventImage downloads a camera event thumbnail encrypted with
// AES-128-CBC using ssecurity as key and segmentIv as IV.
func (c *Cloud) RequestEventImage(baseURL, did, fileID, storeID string) ([]byte, error) {
	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(iv); err != nil {
		return nil, err
	}
	params, err := json.Marshal(map[string]string{
		"did": did, "fileId": fileID, "stoId": storeID,
		"segmentIv": base64.StdEncoding.EncodeToString(iv),
	})
	if err != nil {
		return nil, err
	}
	const apiURL = "/miot/camera/app/v1/img"
	query, _, err := c.encryptQuery(apiURL, string(params))
	if err != nil {
		return nil, err
	}
	query.Set("yetAnotherServiceToken", c.serviceToken())

	req, err := http.NewRequest(http.MethodGet, baseURL+apiURL+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cookie", c.cookies)
	res, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("xiaomi: %s %s", res.Status, shortCloudBody(body))
	}
	return DecryptEventImage(body, c.ssecurity, iv)
}

// DecryptEventImage removes PKCS#7 padding and validates the JPEG magic.
func DecryptEventImage(body, key, iv []byte) ([]byte, error) {
	if len(body) == 0 || len(body)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("xiaomi: not an encrypted image (%d bytes)", len(body))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	image := make([]byte, len(body))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(image, body)
	if pad := int(image[len(image)-1]); pad >= 1 && pad <= aes.BlockSize {
		image = image[:len(image)-pad]
	}
	if !bytes.HasPrefix(image, []byte{0xFF, 0xD8}) {
		return nil, errors.New("xiaomi: decrypted thumbnail is not a JPEG")
	}
	return image, nil
}

func (c *Cloud) serviceToken() string {
	for _, part := range strings.Split(c.cookies, "; ") {
		if token, ok := strings.CutPrefix(part, "serviceToken="); ok {
			return token
		}
	}
	return ""
}

func shortCloudBody(body []byte) string {
	if len(body) > 200 {
		body = body[:200]
	}
	return strings.ToValidUTF8(string(body), "?")
}

// GetXiaomiEvents reads the Mi Home cloud event list for a camera (typically
// 20-30s behind real time; useful as an event source/reconciliation).
func GetXiaomiEvents(cfg XiaomiCloudConfig, did, model, region string, minutes, limit int) ([]byte, error) {
	if minutes <= 0 {
		minutes = 60
	}
	if limit <= 0 {
		limit = 10
	}
	session, err := SignInWithToken(cfg.UserID, cfg.Token, region)
	if err != nil {
		return nil, fmt.Errorf("xiaomi cloud auth: %w", err)
	}
	c := cloudFromSession(session)
	end := time.Now().UnixMilli()
	params := fmt.Sprintf(
		`{"did":"%s","model":"%s","doorBell":false,"eventType":"Default","needMerge":true,"sortType":"DESC","region":"%s","language":"en","beginTime":%d,"endTime":%d,"limit":%d}`,
		did, model, strings.ToUpper(region), end-int64(minutes)*60_000, end, limit,
	)
	return c.RequestGet(cameraEventBaseURL(region), "/common/app/get/eventlist", params)
}

// GetXiaomiEventImage fetches and decrypts an event thumbnail.
func GetXiaomiEventImage(cfg XiaomiCloudConfig, did, fileID, storeID, region string) ([]byte, error) {
	session, err := SignInWithToken(cfg.UserID, cfg.Token, region)
	if err != nil {
		return nil, fmt.Errorf("xiaomi cloud auth: %w", err)
	}
	return cloudFromSession(session).RequestEventImage(processorBaseURL(region), did, fileID, storeID)
}
