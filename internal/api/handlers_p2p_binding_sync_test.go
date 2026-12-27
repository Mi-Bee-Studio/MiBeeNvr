package api

import (
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/stretchr/testify/require"
)

// 2026-12-27：扫码绑定把账号换成 mickey 后，M1 遗留的
// p2p.association.confirmed 仍是 2026-11-10 的 p2p-test，
// /api/p2p/viewer.associ_name 读到旧账号。以平台实时 bindings 为准同步。
func TestSyncLegacyAssociationFromBindings(t *testing.T) {
	h := &Handler{config: &config.Config{}}
	h.config.P2P.Association = &config.P2PAssociationState{
		Confirmed: &config.P2PAssociationEntry{
			PlatformUserID: "p2p-test", PlatformUsername: "p2p-test",
			DisplayName: "p2p-test",
		},
	}

	h.syncLegacyAssociation([]p2pBindingEntryView{{AppAccountID: "mickey"}})
	require.NotNil(t, h.config.P2P.Association)
	require.Equal(t, "mickey", h.config.P2P.Association.Confirmed.DisplayName)

	h.syncLegacyAssociation(nil)
	require.Nil(t, h.config.P2P.Association, "解绑后遗留关联槽位应清空")
}
