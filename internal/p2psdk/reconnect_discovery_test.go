package peer

// reconnect_discovery_test.go — 联邦 mesh 伸缩对设备透明的重连契约（#62 平台侧
// 单节点收缩 / 临时节点到期）：
//   - 重连梯级的每一级都要重新走发现（resolveDialTarget），不能直拨静态
//     ServerURL——节点收缩后，设备必须自动落在存活节点上，不需要人工改配置；
//   - 梯级握手收到 node_draining 时丢弃发现缓存（authclose.go 对该关闭的
//     既有承诺「clients with discovery re-run it」在梯级上同样成立）；
//   - 发现的节点在 readyz 探测与拨号之间死掉（probe race）时，该级退回
//     配置 URL 直拨一次（connect() 的既有回退，梯级同样要有）。

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

// switchableNodeList serves a /api/nodes answer whose signal_url is
// switchable at test time, plus the 200 /readyz discovery probes.
type switchableNodeList struct {
	mu     sync.Mutex
	signal string
	hits   *atomic.Int64
}

func (s *switchableNodeList) setSignal(url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.signal = url
}

func (s *switchableNodeList) currentSignal() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.signal
}

func newSwitchableNodeList(t *testing.T, initial string) (nodesURL string, f *switchableNodeList) {
	t.Helper()
	f = &switchableNodeList{signal: initial, hits: &atomic.Int64{}}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readyz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		f.hits.Add(1)
		_, _ = w.Write([]byte(`{"nodes":[{"node_id":"nd-a","name":"a","online":true,` +
			`"signal_url":"` + f.currentSignal() + `"}]}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/api/nodes", f
}

// newWelcomeSignal serves a signaling WS that answers every hello with a
// Welcome carrying sessionID; hellos counts handshakes completed. The
// discovery readiness probe hits the signal host's /readyz, so that is
// served too.
func newWelcomeSignal(t *testing.T, sessionID string) (url string, hellos *atomic.Int64) {
	t.Helper()
	up := websocket.Upgrader{}
	hellos = &atomic.Int64{}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readyz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			_, raw, err := c.ReadMessage()
			if err != nil {
				return
			}
			msg, err := ParseAndValidate(raw)
			if err != nil || msg.Type != MessageTypeHello {
				return
			}
			hellos.Add(1)
			data, err := Marshal(MessageTypeWelcome, Welcome{SessionID: sessionID})
			if err != nil {
				return
			}
			_ = c.SetWriteDeadline(time.Now().Add(2 * time.Second))
			if err := c.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/signal", hellos
}

// newDrainingSignal serves a signaling WS that consumes the hello and closes
// with the #163 node_draining handshake close (1013). /readyz is served for
// the discovery probe, same as the live node.
func newDrainingSignal(t *testing.T) string {
	t.Helper()
	up := websocket.Upgrader{}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readyz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_, _, _ = c.ReadMessage()
		_ = c.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseTryAgainLater, closeReasonNodeDraining),
			time.Now().Add(time.Second))
		_ = c.Close()
	}))
	t.Cleanup(srv.Close)
	return "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/signal"
}

// deadSignalURL returns a bound-then-closed ws:// URL: dials fail fast.
func deadSignalURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/signal"
	srv.Close()
	return url
}

// resetDiscoveryIsolates a test from other tests' cached answers: the
// discovery map is swapped wholesale, the endpoint sync.Map is snapshotted,
// cleared, and restored on cleanup (sync.Map cannot be copied).
func resetDiscoveryIsolates(t *testing.T) {
	t.Helper()
	saved := discoveryCache
	savedEndpoint := map[string]endpointResult{}
	endpointCache.Range(func(k, v any) bool {
		if key, ok := k.(string); ok {
			if r, ok := v.(endpointResult); ok {
				savedEndpoint[key] = r
			}
		}
		endpointCache.Delete(k)
		return true
	})
	discoveryCache = make(map[string]discoveryResult)
	// Dead-node probes (the probe-race fallback path) otherwise burn the
	// full 3s probe budget per rung.
	savedProbeTimeout := nodeProbeTimeout
	nodeProbeTimeout = 100 * time.Millisecond
	t.Cleanup(func() {
		discoveryCache = saved
		nodeProbeTimeout = savedProbeTimeout
		endpointCache.Range(func(k, _ any) bool { endpointCache.Delete(k); return true })
		for k, v := range savedEndpoint {
			endpointCache.Store(k, v)
		}
	})
}

// ladderClient builds a bare signalingClient for ladder-step tests: no
// session yet (hello path), static ServerURL as configured. Its logs are
// buffered and dumped on failure to ease triage.
func ladderClient(t *testing.T, nodesURL, serverURL string) *signalingClient {
	t.Helper()
	var buf muBuffer
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("signaling client log:\n%s", buf.String())
		}
	})
	return &signalingClient{
		cfg:    SignalingConfig{NodesURL: nodesURL, ServerURL: serverURL},
		logger: slog.New(slog.NewTextHandler(&buf, nil)),
	}
}

// muBuffer is a tiny mutex-guarded byte buffer for slog output.
type muBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *muBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *muBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestReconnectAttemptDialsDiscoveredEndpoint(t *testing.T) {
	resetDiscoveryIsolates(t)
	welcomeURL, hellos := newWelcomeSignal(t, "sess-disc")
	nodesURL, _ := newSwitchableNodeList(t, welcomeURL)
	dead := deadSignalURL(t)

	sc := ladderClient(t, nodesURL, dead)
	// 静态 ServerURL 已死：修前梯级直拨它必然失败；修后经发现落在
	// 存活节点上。
	require.True(t, sc.reconnectAttempt(0), "ladder must land on the discovered live node")
	require.EqualValues(t, 1, hellos.Load())
}

func TestReconnectAttemptResumeRedialAlsoDiscovers(t *testing.T) {
	resetDiscoveryIsolates(t)
	welcomeURL, hellos := newWelcomeSignal(t, "sess-resume")
	nodesURL, _ := newSwitchableNodeList(t, welcomeURL)
	dead := deadSignalURL(t)

	sc := ladderClient(t, nodesURL, dead)
	sc.lastSessionID = "old-session"
	sc.lastSeq = 7
	// resume 被拒（本夹具的假服务器只认 hello）→ redial 必须同样走发现，
	// 而不是回头撞死掉的配置 URL。
	require.True(t, sc.reconnectAttempt(0))
	require.GreaterOrEqual(t, hellos.Load(), int64(1))
}

func TestReconnectLadderRediscoversAfterNodeDraining(t *testing.T) {
	resetDiscoveryIsolates(t)
	drainingURL := newDrainingSignal(t)
	welcomeURL, welcomeHellos := newWelcomeSignal(t, "sess-after-drain")
	nodesURL, nodeList := newSwitchableNodeList(t, drainingURL)
	dead := deadSignalURL(t)

	sc := ladderClient(t, nodesURL, dead)

	// 第一级：发现落在 draining 节点，握手被 1013/node_draining 拒——
	// 该级失败但必须丢掉发现缓存（下一级重新发现）。
	require.False(t, sc.reconnectAttempt(0))
	_, cached := cachedEndpoint(nodesURL)
	require.False(t, cached, "node_draining must drop the discovery cache")

	// 平台把 draining 节点从发现列表摘掉（#163 的伸缩瞬间）。
	nodeList.setSignal(welcomeURL)

	// 第二级：重新发现，落在存活节点上，握手成功。
	require.True(t, sc.reconnectAttempt(1), "next rung must re-discover onto the live node")
	require.EqualValues(t, 1, welcomeHellos.Load())
}

func TestReconnectAttemptFallsBackToConfiguredURLWhenDiscoveredDead(t *testing.T) {
	resetDiscoveryIsolates(t)
	welcomeURL, hellos := newWelcomeSignal(t, "sess-fallback")
	nodesURL, _ := newSwitchableNodeList(t, deadSignalURL(t)) // 发现答案指向已死节点
	// probe race：readyz 过了但拨号前死了——该级回退配置 URL 直拨一次
	// （#48 的「每个失败路径都保留 ServerURL」规则，梯级不例外）。
	sc := ladderClient(t, nodesURL, welcomeURL)
	require.True(t, sc.reconnectAttempt(0))
	require.EqualValues(t, 1, hellos.Load())
}
