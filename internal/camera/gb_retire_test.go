package camera

import (
	"context"
	"testing"

	gbsip "github.com/mickeyzzc/gb28181-go/platform/sip"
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
