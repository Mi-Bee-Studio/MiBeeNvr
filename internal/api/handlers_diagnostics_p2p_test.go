package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/p2p"
	peer "github.com/Mi-Bee-Studio/MiBeeNvr/internal/p2psdk"
	"github.com/stretchr/testify/require"
)

// 2026-12-27（#97）：一键诊断包包含远程服务章节——心跳、分账号连接
// 统计、权威绑定镜像与链路事件；不含凭据/服务器地址。
func TestDiagnosticsBundle_IncludesRemoteP2pMetrics(t *testing.T) {
	h, _, _ := setupP2PTestHandler(t)
	p2pMetrics.mu.Lock()
	p2pMetrics.heartbeat = nil
	p2pMetrics.accounts = nil
	p2pMetrics.mu.Unlock()
	h.applyBindingMirror(p2pBindingSnapshot{
		Bindings: []p2pBindingEntryView{{NvrLocalAccount: "admin", AppAccountID: "alpha"}}, Quota: 1,
	}, true, "")
	h.RecordP2pHeartbeat(&peer.HeartbeatExt{BoundCount: 1, Quota: 1}, 75, true, "")
	h.RecordP2pLinkEvent(p2p.Event{At: time.Now(), Type: "connect_request", Detail: "admin"})

	rr := httptest.NewRecorder()
	h.Routes().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/diagnostics/bundle", nil))
	require.Equal(t, http.StatusOK, rr.Code)
	zr, err := zip.NewReader(bytes.NewReader(rr.Body.Bytes()), int64(rr.Body.Len()))
	require.NoError(t, err)
	var raw []byte
	for _, f := range zr.File {
		if f.Name == "p2p-remote-metrics.json" {
			rc, e := f.Open()
			require.NoError(t, e)
			raw, _ = io.ReadAll(rc)
			_ = rc.Close()
		}
	}
	require.NotEmpty(t, raw, "bundle must include p2p-remote-metrics.json")
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	require.Equal(t, float64(1), doc["bound"])
	require.NotEmpty(t, doc["heartbeat"])
	require.NotEmpty(t, doc["accounts"])
	require.NotEmpty(t, doc["events"])
	require.NotContains(t, string(raw), "wss://")
}
