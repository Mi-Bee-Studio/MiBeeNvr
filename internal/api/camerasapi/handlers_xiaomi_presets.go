package camerasapi

import (
	"context"
	"fmt"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/onvif"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/xiaomi"
)

func xiaomiCameraConfig(deps Deps, cameraID string) (*xiaomi.XiaomiCloudConfig, string, string, error) {
	if deps.Config == nil {
		return nil, "", "", fmt.Errorf("xiaomi config not available")
	}
	var did, subdid string
	for i := range deps.Config.Cameras {
		c := &deps.Config.Cameras[i]
		if c.ID != cameraID {
			continue
		}
		did, subdid = c.DID, c.SubDID
		if did == "" {
			const prefix = "xiaomi://"
			if len(c.URL) > len(prefix) && c.URL[:len(prefix)] == prefix {
				did = c.URL[len(prefix):]
			}
		}
		break
	}
	if did == "" {
		return nil, "", "", fmt.Errorf("xiaomi camera %q has no DID", cameraID)
	}
	model := ""
	if deps.DB != nil {
		if row, err := deps.DB.GetCamera(context.Background(), cameraID); err == nil && row != nil {
			model = row.Model
		}
	}
	cfg := &xiaomi.XiaomiCloudConfig{
		UserID: deps.Config.Xiaomi.UserID,
		Token:  deps.Config.Xiaomi.Token,
		Region: deps.Config.Xiaomi.Region,
		SubDID: subdid,
	}
	return cfg, did, model, nil
}

// XiaomiPTZStatus reads the camera's PTZ position via MISS 0x113 (or acquires
// a short-lived control session when nobody is watching).
func XiaomiPTZStatus(deps Deps, cameraID string) (pan, tilt float64, moving bool, err error) {
	if deps.XiaomiPTZStatusFn != nil {
		return deps.XiaomiPTZStatusFn(cameraID)
	}
	rec := (&server{deps: deps}).getXiaomiRecorder(cameraID)
	if rec == nil {
		return 0, 0, false, errXiaomiPTZNotConnected
	}
	pos, err := rec.GetPosition()
	if err != nil {
		return 0, 0, false, err
	}
	return pos.Pan, pos.Tilt, false, nil
}

// XiaomiPTZPresets reads saved positions from the Mi Home cloud (MIoT).
func XiaomiPTZPresets(deps Deps, cameraID string) ([]onvif.PTZPreset, error) {
	if deps.XiaomiPTZPresetsFn != nil {
		return deps.XiaomiPTZPresetsFn(cameraID)
	}
	cfg, did, model, err := xiaomiCameraConfig(deps, cameraID)
	if err != nil {
		return nil, err
	}
	list, err := xiaomi.ListXiaomiPresets(*cfg, did, model)
	if err != nil {
		return nil, err
	}
	out := make([]onvif.PTZPreset, 0, len(list))
	for _, p := range list {
		out = append(out, onvif.PTZPreset{Token: p.Token, Name: p.Name})
	}
	return out, nil
}

// XiaomiPTZGotoPreset recalls a saved position via the cloud MIoT action.
func XiaomiPTZGotoPreset(deps Deps, cameraID, token string) error {
	if deps.XiaomiPTZGotoPresetFn != nil {
		return deps.XiaomiPTZGotoPresetFn(cameraID, token)
	}
	cfg, did, model, err := xiaomiCameraConfig(deps, cameraID)
	if err != nil {
		return err
	}
	return xiaomi.GotoXiaomiPreset(*cfg, did, model, token)
}

// XiaomiPTZZoom runs the model-specific MISS optical zoom command (530).
func XiaomiPTZZoom(deps Deps, cameraID string, zoom float64) error {
	rec := (&server{deps: deps}).getXiaomiRecorder(cameraID)
	if rec == nil {
		return errXiaomiPTZNotConnected
	}
	if zoom < 1 || zoom > 30 {
		return fmt.Errorf("xiaomi: zoom %.2f out of range 1..30", zoom)
	}
	return rec.Command(530, []byte(fmt.Sprintf(`{"value":%d}`, int(zoom*10+0.5))))
}
