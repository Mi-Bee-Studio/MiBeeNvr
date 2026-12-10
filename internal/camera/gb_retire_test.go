package camera

import (
	"context"
	"testing"

	gbsip "github.com/mickeyzzc/gb28181-go/platform/sip"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/stretchr/testify/require"
)

// The SIP server asserts CameraRetirer from the wired enroller value; keep the
// contract compile-checked so a signature drift cannot silently disable
// catalog retirement.
var _ gbsip.CameraRetirer = (*CameraManager)(nil)

// #1292 / gb28181-go#177: a complete catalog no longer listing a channel must
// archive the bound camera instead of leaving a dead entry that always 404s.
func TestRetireGB28181CameraArchivesBoundCamera(t *testing.T) {
	cfg := testConfig()
	mgr, _, db, _ := newTestManagerWithCfg(t, cfg)
	const dev, ch = "34020000001310000001", "34020000001320000001"
	require.NoError(t, mgr.EnsureGB28181Camera(dev, ch, "retire-me", ""))
	id, ok := mgr.GB28181CameraIDByChannel(dev, ch)
	require.True(t, ok)

	require.NoError(t, mgr.RetireGB28181Camera(dev, ch))

	_, ok = mgr.GB28181CameraIDByChannel(dev, ch)
	require.False(t, ok, "retired channel must leave the active config")
	archived, err := db.ListArchivedCameras(context.Background())
	require.NoError(t, err)
	found := false
	for _, c := range archived {
		if c.ID == id {
			found = true
		}
	}
	require.True(t, found, "camera row must be archived, not deleted")

	// A later complete catalog can repeat the retirement; unbound channels are
	// a no-op (the library also retires channels that never had a camera).
	require.NoError(t, mgr.RetireGB28181Camera(dev, ch))
	require.NoError(t, mgr.RetireGB28181Camera(dev, "34020000001320000099"))
}

// #1349: a channel that transiently drops out of the catalog (device reboot,
// partial catalog push) retires its camera; when the channel returns the
// re-enroll must restore the operator's edits instead of factory defaults.
func TestEnsureGB28181Camera_ReEnrollInheritsArchivedEdits(t *testing.T) {
	cfg := testConfig()
	mgr, _, db, _ := newTestManagerWithCfg(t, cfg)
	const dev, ch = "34020000001310000001", "34020000001320000001"
	require.NoError(t, mgr.EnsureGB28181Camera(dev, ch, "catalog-name", ""))
	id, ok := mgr.GB28181CameraIDByChannel(dev, ch)
	require.True(t, ok)

	// Operator edits on the YAML side: rename + audio-in-recordings.
	mgr.configMu.Lock()
	for i := range mgr.cfg.Cameras {
		if mgr.cfg.Cameras[i].ID == id {
			mgr.cfg.Cameras[i].Name = "qianmen-7f"
			mgr.cfg.Cameras[i].AudioInRecordings = true
		}
	}
	mgr.configMu.Unlock()

	require.NoError(t, mgr.RetireGB28181Camera(dev, ch))
	_, ok = mgr.GB28181CameraIDByChannel(dev, ch)
	require.False(t, ok, "retire must archive the camera")

	// The channel re-appears in a later catalog (fresh catalog name must NOT
	// win over the archived operator edit).
	require.NoError(t, mgr.EnsureGB28181Camera(dev, ch, "catalog-name", ""))
	id2, ok := mgr.GB28181CameraIDByChannel(dev, ch)
	require.True(t, ok)
	require.Equal(t, id, id2, "re-enroll must keep the archived camera's ID")

	mgr.configMu.Lock()
	var cam config.CameraConfig
	for i := range mgr.cfg.Cameras {
		if mgr.cfg.Cameras[i].ID == id2 {
			cam = mgr.cfg.Cameras[i]
		}
	}
	mgr.configMu.Unlock()
	require.Equal(t, "qianmen-7f", cam.Name, "operator rename must survive re-enroll")
	require.True(t, cam.AudioInRecordings, "operator audio edit must survive re-enroll")
	require.Equal(t, dev, cam.GB28181.DeviceID)
	require.Equal(t, ch, cam.GB28181.ChannelID)

	// The DB side (group_name column) survives the archive by row
	// preservation; sanity-check the row came back unarchived.
	rows, err := db.ListCameras(context.Background())
	require.NoError(t, err)
	found := false
	for _, r := range rows {
		if r.ID == id2 {
			found = true
		}
	}
	require.True(t, found, "re-enrolled camera must be listed again")
}
