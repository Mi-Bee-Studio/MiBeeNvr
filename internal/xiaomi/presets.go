// SPDX-License-Identifier: MIT
//
// Xiaomi cloud MIoT preset (saved-position) support, based on the community
// reverse-engineered MIoT property sets used by SincereXIA/xiaomi-onvif and
// genosajd/xiaomi-pc-view. No Xiaomi proprietary SDK is used.

package xiaomi

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// XiaomiPreset is a camera-side saved position read from MIoT cloud properties.
type XiaomiPreset struct {
	Token    string `json:"token"`
	Name     string `json:"name"`
	Location string `json:"location"`
}

type xiaomiPresetPropSet struct {
	ListSIID     int
	ListPIID     int
	GotoSIID     int
	GotoPIID     int
	PositionSIID int
	PositionPIID int
}

// xiaomiPresetPropSets returns the known MIoT property groups in probe order.
// CW/Outdoor cameras use siid 9 (6.12 = current position); standard indoor
// PTZ cameras use siid 10 (camera-fav-area).
func xiaomiPresetPropSets(model string) []xiaomiPresetPropSet {
	cw := xiaomiPresetPropSet{ListSIID: 9, ListPIID: 1, GotoSIID: 9, GotoPIID: 2, PositionSIID: 6, PositionPIID: 12}
	standard := xiaomiPresetPropSet{ListSIID: 10, ListPIID: 1, GotoSIID: 10, GotoPIID: 2}
	if strings.HasPrefix(model, "isa.camera.") || model == "xiaomi.camera.083ac1" {
		return []xiaomiPresetPropSet{cw, standard}
	}
	return []xiaomiPresetPropSet{standard, cw}
}

func buildMIoTPropGetParams(did string, siid, piid int) string {
	b, _ := json.Marshal(map[string]any{
		"params": []map[string]any{{"did": did, "siid": siid, "piid": piid}},
	})
	return string(b)
}

func buildMIoTPropSetParams(did string, siid, piid int, value any) string {
	b, _ := json.Marshal(map[string]any{
		"params": []map[string]any{{"did": did, "siid": siid, "piid": piid, "value": value}},
	})
	return string(b)
}

// parseXiaomiPresetValue handles both MIoT encodings:
//   - a JSON string array of {"idx":1,"location":"...","name":"<base64|plain>"}
//   - a JSON array of {"idx":1,"location":1,"pos":[x,y],"scale":10,"name":"..."}
func parseXiaomiPresetValue(value any) []XiaomiPreset {
	raw := value
	if s, ok := value.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" || s == "[]" {
			return nil
		}
		if err := json.Unmarshal([]byte(s), &raw); err != nil {
			return nil
		}
	}
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]XiaomiPreset, 0, len(items))
	for i, item := range items {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		var token string
		if idx, ok := obj["idx"]; ok {
			token = fmt.Sprintf("%v", idx)
		} else {
			token = strconv.Itoa(i + 1)
		}
		loc := ""
		if v, ok := obj["location"]; ok {
			loc = fmt.Sprintf("%v", v)
		}
		name := ""
		if v, ok := obj["name"]; ok {
			name = decodeXiaomiPresetName(fmt.Sprintf("%v", v))
		}
		if name == "" {
			name = "Preset " + token
		}
		out = append(out, XiaomiPreset{Token: token, Name: name, Location: loc})
	}
	return out
}

func decodeXiaomiPresetName(s string) string {
	if s == "" {
		return ""
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil &&
		utf8.Valid(b) && isPrintablePresetName(string(b)) {
		return string(b)
	}
	return s
}

func isPrintablePresetName(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// miotPropGet calls /miotspec/prop/get using the authenticated Cloud session.
// The MIoT cloud answers with {"result":[{"value":…}]} on most models but a
// bare [{…}] array on others (observed live on an indoor PT camera,
// 2026-12-26 acceptance run) — both shapes are accepted.
func (c *Cloud) miotPropGet(did string, siid, piid int) (any, error) {
	res, err := c.Request(getAPIBaseURL(c.region), "/miotspec/prop/get",
		buildMIoTPropGetParams(did, siid, piid), nil)
	if err != nil {
		return nil, err
	}
	type propValue struct {
		Value any `json:"value"`
	}
	var obj struct {
		Result []propValue `json:"result"`
	}
	if err := json.Unmarshal(res, &obj); err != nil {
		var arr []propValue
		if aerr := json.Unmarshal(res, &arr); aerr != nil {
			return nil, fmt.Errorf("xiaomi: parse miotspec prop/get: %w", err)
		}
		if len(arr) == 0 {
			return nil, fmt.Errorf("xiaomi: empty miotspec prop/get result")
		}
		return arr[0].Value, nil
	}
	if len(obj.Result) == 0 {
		return nil, fmt.Errorf("xiaomi: empty miotspec prop/get result")
	}
	return obj.Result[0].Value, nil
}

// miotPropSet calls /miotspec/prop/set using the authenticated Cloud session.
func (c *Cloud) miotPropSet(did string, siid, piid int, value any) error {
	res, err := c.Request(getAPIBaseURL(c.region), "/miotspec/prop/set",
		buildMIoTPropSetParams(did, siid, piid, value), nil)
	if err != nil {
		return err
	}
	type propCode struct {
		Code int `json:"code"`
	}
	var obj struct {
		Result []propCode `json:"result"`
	}
	if err := json.Unmarshal(res, &obj); err != nil {
		var arr []propCode
		if aerr := json.Unmarshal(res, &arr); aerr != nil {
			return fmt.Errorf("xiaomi: parse miotspec prop/set: %w", err)
		}
		obj.Result = arr
	}
	if len(obj.Result) > 0 && obj.Result[0].Code != 0 {
		return fmt.Errorf("xiaomi: miotspec prop/set failed with code %d", obj.Result[0].Code)
	}
	return nil
}

func cloudFromSession(session *CloudSession) *Cloud {
	return &Cloud{
		client:    session.client,
		sid:       "xiaomiio",
		region:    session.Region,
		ssecurity: session.ssecurity,
		cookies:   session.cookies,
		userID:    session.UserID,
	}
}

// ListXiaomiPresets reads saved PTZ positions from the Xiaomi cloud.
func ListXiaomiPresets(cfg XiaomiCloudConfig, did, model string) ([]XiaomiPreset, error) {
	session, err := SignInWithToken(cfg.UserID, cfg.Token, cfg.Region)
	if err != nil {
		return nil, fmt.Errorf("xiaomi cloud auth: %w", err)
	}
	c := cloudFromSession(session)
	var lastErr error
	for _, set := range xiaomiPresetPropSets(model) {
		value, err := c.miotPropGet(did, set.ListSIID, set.ListPIID)
		if err != nil {
			lastErr = err
			continue
		}
		if presets := parseXiaomiPresetValue(value); len(presets) > 0 {
			return presets, nil
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return []XiaomiPreset{}, nil
}

// GotoXiaomiPreset recalls a saved position by its token (preset idx), trying
// each known MIoT goto property in model-specific order.
func GotoXiaomiPreset(cfg XiaomiCloudConfig, did, model, token string) error {
	presets, err := ListXiaomiPresets(cfg, did, model)
	if err != nil {
		return err
	}
	var chosen *XiaomiPreset
	for i := range presets {
		if presets[i].Token == token {
			chosen = &presets[i]
			break
		}
	}
	if chosen == nil {
		return fmt.Errorf("xiaomi: preset %q not found", token)
	}
	session, err := SignInWithToken(cfg.UserID, cfg.Token, cfg.Region)
	if err != nil {
		return fmt.Errorf("xiaomi cloud auth: %w", err)
	}
	c := cloudFromSession(session)
	var value any = chosen.Location
	if value == "" {
		value = chosen.Token
	}
	var lastErr error
	for _, set := range xiaomiPresetPropSets(model) {
		if err := c.miotPropSet(did, set.GotoSIID, set.GotoPIID, value); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	return lastErr
}
