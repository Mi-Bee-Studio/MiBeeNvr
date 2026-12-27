package p2p

import (
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	peer "github.com/Mi-Bee-Studio/MiBeeNvr/internal/p2psdk"
	"github.com/stretchr/testify/require"
)

// 2026-12-27（#95）：绑定数驱动长连生命周期；状态变化先在心跳中
// 申报 update_pending+rev，收到 ACK 后才清除，更新不半提交。
func TestSetBindingState_LifecycleAndUpdateHandshake(t *testing.T) {
	m := New(config.P2PConfig{}, "127.0.0.1:9090", t.TempDir()+"/state.json", nil, nil)
	require.True(t, m.bindingActive.Load(), "legacy/unknown state keeps existing behavior")

	m.SetBindingState(2, 4, "digest-a")
	require.True(t, m.bindingActive.Load())
	ext := m.heartbeatExt()
	require.Equal(t, 2, ext.BoundCount)
	require.Equal(t, 4, ext.Quota)
	require.Equal(t, "digest-a", ext.BindingsDigest)
	require.True(t, ext.UpdatePending)
	require.Positive(t, ext.Rev)

	// 收到对端 ACK 后清除更新标识
	m.OnHeartbeatExt(&peer.HeartbeatExt{UpdateAck: ext.Rev})
	require.False(t, m.heartbeatExt().UpdatePending)

	// 同一快照重复同步不改变 revision
	rev := m.heartbeatExt().Rev
	m.SetBindingState(2, 4, "digest-a")
	require.Equal(t, rev, m.heartbeatExt().Rev)
	require.False(t, m.heartbeatExt().UpdatePending)

	// 最后一条解绑 → 停长连、落在线态、发离线事件
	m.SetBindingState(0, 4, "digest-b")
	require.False(t, m.bindingActive.Load())
	require.False(t, m.online.Load())
	require.True(t, m.heartbeatExt().UpdatePending)
	foundOffline := false
	for _, ev := range m.RecentEvents() {
		if ev.Type == "offline" {
			foundOffline = true
		}
	}
	require.True(t, foundOffline, "full unbind must emit offline event")

	// 重新首绑 → 恢复拨号能力
	m.SetBindingState(1, 4, "digest-c")
	require.True(t, m.bindingActive.Load())
}
