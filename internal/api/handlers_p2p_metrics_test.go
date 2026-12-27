package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/p2p"
	peer "github.com/Mi-Bee-Studio/MiBeeNvr/internal/p2psdk"
	"github.com/stretchr/testify/require"
)

// 2026-12-27（#96）：NVR 仪表盘心跳折线 + 每本地账号连接申请/质量图数据源。
func TestP2pMetrics_HeartbeatAndPerAccountSeries(t *testing.T) {
	h, _, _ := setupP2PTestHandler(t)
	p2pMetrics.mu.Lock()
	p2pMetrics.heartbeat = nil
	p2pMetrics.accounts = nil
	p2pMetrics.mu.Unlock()
	h.RecordP2pBindingSnapshot(p2pBindingSnapshot{
		Bindings: []p2pBindingEntryView{
			{NvrLocalAccount: "admin", AppAccountID: "alpha"},
			{NvrLocalAccount: "operator", AppAccountID: "beta"},
		},
		Quota: 4,
	})
	h.RecordP2pHeartbeat(&peer.HeartbeatExt{BoundCount: 2, Quota: 4}, 87, true, "")
	h.RecordP2pLinkEvent(p2p.Event{At: time.Now(), Type: "connect_request", Detail: "admin"})
	h.RecordP2pLinkEvent(p2p.Event{At: time.Now(), Type: "tunnel_up", Detail: "admin"})
	h.RecordP2pLinkEvent(p2p.Event{At: time.Now(), Type: "rejected", Detail: "device_busy"})

	rr := httptest.NewRecorder()
	h.Routes().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/p2p/metrics?hours=24", nil))
	require.Equal(t, http.StatusOK, rr.Code)
	var out p2pMetricsResponse
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out))
	require.Len(t, out.Heartbeat, 1)
	require.Equal(t, 87, out.Heartbeat[0].RttMs)
	require.True(t, out.Heartbeat[0].HeartbeatOK)
	require.Len(t, out.Accounts, 2)
	var admin *p2pAccountMetrics
	for i := range out.Accounts {
		if out.Accounts[i].NvrAccount == "admin" {
			admin = &out.Accounts[i]
		}
	}
	require.NotNil(t, admin)
	require.Equal(t, "alpha", admin.AppAccount)
	require.Equal(t, 1, admin.ConnectRequests)
	require.Equal(t, 1, admin.ConnectSuccess)
}
