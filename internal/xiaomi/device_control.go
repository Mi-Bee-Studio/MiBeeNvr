// SPDX-License-Identifier: MIT
//
// Conservative Xiaomi cloud MIoT device controls (spotlight / siren) based on
// public community protocol mappings. Only explicitly whitelisted actions and
// property IDs are writable; no arbitrary MIoT writes are exposed.

package xiaomi

import "fmt"

type xiaomiMIoTProp struct {
	SIID int
	PIID int
}

// xiaomiControlProps lists model-family-scoped property IDs verified in
// community integrations (SincereXIA/xiaomi-onvif, genosajd/xiaomi-pc-view).
// An absent entry means the control is not supported for that model.
var xiaomiControlProps = map[string]map[string]xiaomiMIoTProp{
	"spotlight": {
		"isa.camera.700sa":       {SIID: 6, PIID: 16}, // hl-filllight-switch
		"isa.camera.cw500":       {SIID: 6, PIID: 16},
		"isa.camera.hlc8":        {SIID: 6, PIID: 16},
		"isa.camera.hlc9a":       {SIID: 6, PIID: 16},
		"isa.camera.cw501d":      {SIID: 6, PIID: 16},
		"chuangmi.camera.039c01": {SIID: 6, PIID: 16},
		"chuangmi.camera.069a01": {SIID: 6, PIID: 16},
	},
	"spotlight_brightness": {
		"isa.camera.700sa": {SIID: 6, PIID: 11}, // hl-filllight-lum 0..100
		"isa.camera.cw500": {SIID: 6, PIID: 11},
		"isa.camera.hlc8":  {SIID: 6, PIID: 11},
	},
	"siren": {
		"isa.camera.700sa": {SIID: 6, PIID: 10}, // hl-audible-alarm
		"isa.camera.cw500": {SIID: 6, PIID: 10},
		"isa.camera.hlc8":  {SIID: 6, PIID: 10},
	},
}

// XiaomiControlProp resolves the whitelisted MIoT property for a model/action.
func XiaomiControlProp(action, model string) (xiaomiMIoTProp, bool) {
	byModel, ok := xiaomiControlProps[action]
	if !ok {
		return xiaomiMIoTProp{}, false
	}
	prop, ok := byModel[model]
	return prop, ok
}

// SetXiaomiControl writes a whitelisted boolean or bounded integer property
// through the authenticated Xiaomi cloud session.
func SetXiaomiControl(cfg XiaomiCloudConfig, did, model, action string, value any) error {
	prop, ok := XiaomiControlProp(action, model)
	if !ok {
		return fmt.Errorf("xiaomi: control %q is not supported for model %q", action, model)
	}
	switch action {
	case "spotlight", "siren":
		on, ok := value.(bool)
		if !ok {
			return fmt.Errorf("xiaomi: %s expects a boolean", action)
		}
		if on {
			value = 1
		} else {
			value = 0
		}
	case "spotlight_brightness":
		v, ok := value.(int)
		if !ok || v < 0 || v > 100 {
			return fmt.Errorf("xiaomi: spotlight_brightness expects 0..100")
		}
	default:
		return fmt.Errorf("xiaomi: unknown control %q", action)
	}
	session, err := SignInWithToken(cfg.UserID, cfg.Token, cfg.Region)
	if err != nil {
		return fmt.Errorf("xiaomi cloud auth: %w", err)
	}
	return cloudFromSession(session).miotPropSet(did, prop.SIID, prop.PIID, value)
}
