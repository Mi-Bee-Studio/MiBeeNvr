package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/stretchr/testify/require"
)

// 2026-12-27 远程服务根治（#94/#95）：绑定镜像以平台为准，
// 本地账号维度多绑定、名额由云端下发、默认回落 1；绑定数变化
// 必须驱动长连状态机。
func TestBindingMirror_DefaultQuotaOneAndBindingState(t *testing.T) {
	h := &Handler{config: &config.Config{}}
	agent := &fakeP2PAgent{}
	h.SetP2PAgent(agent)

	h.applyBindingMirror(p2pBindingSnapshot{
		Bindings: []p2pBindingEntryView{}, Quota: 0,
	}, true, "")
	m := h.bindingMirrorSnapshot()
	require.Equal(t, 1, m.Quota, "unbound/offline fallback must be one slot")
	require.Equal(t, 0, m.BoundCount)
	require.Equal(t, 1, m.Remaining)
	require.Equal(t, 0, agent.bound)
	require.False(t, agent.active)

	h.applyBindingMirror(p2pBindingSnapshot{
		Bindings: []p2pBindingEntryView{
			{NvrLocalAccount: "admin", AppAccountID: "alpha"},
			{NvrLocalAccount: "operator", AppAccountID: "beta"},
		},
		Quota: 4, QuotaSource: "entitlement", QuotaRevision: 7,
	}, true, "")
	m = h.bindingMirrorSnapshot()
	require.Equal(t, 4, m.Quota)
	require.Equal(t, 2, m.BoundCount)
	require.Equal(t, 2, m.Remaining)
	require.Equal(t, "entitlement", m.QuotaSource)
	require.Equal(t, 7, m.QuotaRevision)
	require.NotEmpty(t, m.Digest)
	require.Equal(t, 2, agent.bound)
	require.True(t, agent.active)

	firstDigest := m.Digest
	h.applyBindingMirror(p2pBindingSnapshot{
		Bindings: []p2pBindingEntryView{
			{NvrLocalAccount: "admin", AppAccountID: "alpha"},
			{NvrLocalAccount: "operator", AppAccountID: "beta"},
		},
		Quota: 4, QuotaSource: "entitlement", QuotaRevision: 7,
	}, true, "")
	require.Equal(t, firstDigest, h.bindingMirrorSnapshot().Digest, "digest must be stable")

	h.applyBindingMirror(p2pBindingSnapshot{Bindings: nil, Quota: 4}, true, "")
	require.Equal(t, 0, agent.bound)
	require.False(t, agent.active, "all unbound must close the long connection")
}

func TestFetchPlatformBindings_ParsesQuotaMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/device/bindings", r.URL.Path)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"bindings": []map[string]string{
				{"nvr_local_account": "admin", "app_account_id": "alpha"},
			},
			"quota": 4, "quota_source": "entitlement", "quota_revision": 9,
		})
	}))
	defer srv.Close()
	snap, err := fetchPlatformBindings(context.Background(), srv.URL, "tok")
	require.NoError(t, err)
	require.Equal(t, 4, snap.Quota)
	require.Equal(t, "entitlement", snap.QuotaSource)
	require.Equal(t, 9, snap.QuotaRevision)
	require.Len(t, snap.Bindings, 1)
}
