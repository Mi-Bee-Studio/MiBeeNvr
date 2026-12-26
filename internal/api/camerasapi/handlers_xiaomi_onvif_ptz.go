// SPDX-License-Identifier: MIT
//
// Minimal ONVIF-style PTZ SOAP proxy for Xiaomi cameras. Exposes a single
// HTTP endpoint that third-party NVRs (e.g. Frigate) can use to drive
// Xiaomi PTZ without implementing the full ONVIF Device/Media service set.

package camerasapi

import (
	"encoding/xml"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
)

const xiaomiPTZSOAPCap = 64 << 10

type xiaomiSOAPEnvelope struct {
	XMLName xml.Name `xml:"Envelope"`
	Body    struct {
		Inner xml.Name
		Raw   []byte `xml:",innerxml"`
	} `xml:"Body"`
}

type xiaomiSOAPVelocity struct {
	X float64 `xml:"x"`
	Y float64 `xml:"y"`
}

type xiaomiSOAPContinuousMove struct {
	Velocity xiaomiSOAPVelocity `xml:"Velocity"`
}

type xiaomiSOAPGotoPreset struct {
	PresetToken string `xml:"PresetToken"`
}

func writeXiaomiSOAP(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/soap+xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?>`+
		`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"><s:Body>`+body+`</s:Body></s:Envelope>`)
}

// handleXiaomiONVIFPTZ handles POST /api/cameras/{id}/xiaomi/onvif/ptz.
// Supported actions: ContinuousMove, Stop, GetStatus, GetPresets, GotoPreset.
func (s *server) handleXiaomiONVIFPTZ(w http.ResponseWriter, r *http.Request) {
	cameraID := chi.URLParam(r, "id")
	if !s.requireXiaomiCamera(w, r) {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, xiaomiPTZSOAPCap))
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid SOAP body")
		return
	}
	var env xiaomiSOAPEnvelope
	if err := xml.Unmarshal(raw, &env); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid SOAP XML")
		return
	}
	action := soapActionName(env.Body.Raw)
	if action == "" {
		WriteError(w, http.StatusBadRequest, "empty SOAP body")
		return
	}
	motor := func(dir string, speed int) error {
		return s.xiaomiMotorCommand(cameraID, dir, speed)
	}
	switch action {
	case "ContinuousMove":
		var cm xiaomiSOAPContinuousMove
		if err := xml.Unmarshal(env.Body.Raw, &cm); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid Move velocity")
			return
		}
		v := cm.Velocity
		ax, ay := absFloat(v.X), absFloat(v.Y)
		switch {
		case ax < 0.1 && ay < 0.1:
			if err := motor("stop", 0); err != nil {
				WriteError(w, s.xiaomiPTZStatusCode(err), err.Error())
				return
			}
		case ay >= ax:
			if v.Y > 0 {
				err = motor("up", speedFromVelocity(ay))
			} else {
				err = motor("down", speedFromVelocity(ay))
			}
			if err != nil {
				WriteError(w, s.xiaomiPTZStatusCode(err), err.Error())
				return
			}
		default:
			if v.X > 0 {
				err = motor("right", speedFromVelocity(ax))
			} else {
				err = motor("left", speedFromVelocity(ax))
			}
			if err != nil {
				WriteError(w, s.xiaomiPTZStatusCode(err), err.Error())
				return
			}
		}
		writeXiaomiSOAP(w, `<ContinuousMoveResponse/>`)
	case "Stop":
		if s.deps.XiaomiHold != nil {
			s.deps.XiaomiHold.Stop(cameraID, motor)
		} else if err := motor("stop", 0); err != nil {
			WriteError(w, s.xiaomiPTZStatusCode(err), err.Error())
			return
		}
		writeXiaomiSOAP(w, `<StopResponse/>`)
	case "GetStatus":
		pan, tilt, moving, err := XiaomiPTZStatus(s.deps, cameraID)
		if err != nil {
			WriteError(w, s.xiaomiPTZStatusCode(err), err.Error())
			return
		}
		status := "IDLE"
		if moving {
			status = "MOVING"
		}
		writeXiaomiSOAP(w, `<GetStatusResponse><PTZStatus><Status>`+
			`<MoveStatus>`+status+`</MoveStatus>`+
			`<Position><Pan>`+strconv.FormatFloat(pan, 'f', 4, 64)+`</Pan>`+
			`<Tilt>`+strconv.FormatFloat(tilt, 'f', 4, 64)+`</Tilt>`+
			`<Zoom>0</Zoom></Position></Status></PTZStatus></GetStatusResponse>`)
	case "GetPresets":
		presets, err := XiaomiPTZPresets(s.deps, cameraID)
		if err != nil {
			WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		var b strings.Builder
		b.WriteString(`<GetPresetsResponse>`)
		for _, p := range presets {
			b.WriteString(`<Preset><Token>` + xmlEscape(p.Token) + `</Token><Name>` + xmlEscape(p.Name) + `</Name></Preset>`)
		}
		b.WriteString(`</GetPresetsResponse>`)
		writeXiaomiSOAP(w, b.String())
	case "GotoPreset":
		var req xiaomiSOAPGotoPreset
		if err := xml.Unmarshal(env.Body.Raw, &req); err != nil || req.PresetToken == "" {
			WriteError(w, http.StatusBadRequest, "PresetToken is required")
			return
		}
		if err := XiaomiPTZGotoPreset(s.deps, cameraID, req.PresetToken); err != nil {
			WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeXiaomiSOAP(w, `<GotoPresetResponse/>`)
	default:
		WriteError(w, http.StatusBadRequest, "unsupported ONVIF PTZ action: "+action)
	}
}

func soapActionName(body []byte) string {
	dec := xml.NewDecoder(strings.NewReader(string(body)))
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if se, ok := tok.(xml.StartElement); ok {
			return se.Name.Local
		}
	}
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func speedFromVelocity(v float64) int {
	s := int(v*100 + 0.5)
	if s < 1 {
		s = 1
	}
	if s > 100 {
		s = 100
	}
	return s
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
