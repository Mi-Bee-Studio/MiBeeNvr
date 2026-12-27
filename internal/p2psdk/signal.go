package peer

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// writeTimeout is the maximum time to wait for a WebSocket write.
const writeTimeout = 10 * time.Second

// keepaliveInterval is how often the client sends an app-level ping. It is
// half the server's idle timeout (30s) and the SDK read timeout (30s) so one
// lost ping/pong never lets either side's deadline expire. A variable (not a
// const) so tests can shorten it; guarded by keepaliveMu because a previous
// test's keepalive goroutine may still read it while the next test writes it.
var (
	keepaliveMu       sync.Mutex
	keepaliveInterval = 10 * time.Second
)

func currentKeepaliveInterval() time.Duration {
	keepaliveMu.Lock()
	defer keepaliveMu.Unlock()
	return keepaliveInterval
}

func setKeepaliveInterval(d time.Duration) {
	keepaliveMu.Lock()
	defer keepaliveMu.Unlock()
	keepaliveInterval = d
}

// signalingClient manages a WebSocket connection to the signaling server.
//
// one client per peer connection — negligible, and the current grouping keeps
// the #35 idle-suppression bookkeeping fields adjacent to their docs.
//
//nolint:govet // fieldalignment: 376→304 pointer bytes is a 72B/instance gain;
type signalingClient struct {
	// #35 ① keepalive idle suppression (syncthing pingSender pattern): any
	// write inside the last half-interval means real traffic already fed both
	// idle timers — the scheduled ping is skipped. Busy sessions stop paying
	// the per-ping tax (~5700 redundant frames/day for an idle-heavy device).
	lastWriteAt time.Time
	// #35 ② short-lived-session cooldown bookkeeping: connectedAt marks this
	// connection's establishment; consecutive short lifetimes stack a cooldown
	// on top of the exponential backoff (crash-loop / sweep-boundary peers must
	// not hammer both sides at the normal reconnect pace).
	connectedAt      time.Time
	onClose          func(error)
	conn             *websocket.Conn
	closeCh          chan struct{}
	logger           *slog.Logger
	done             chan struct{}
	onMessage        func([]byte)
	onReconnect      func()
	lastSessionID    string
	cfg              SignalingConfig
	deviceKey        ed25519.PrivateKey
	lastSeq          uint64
	shortLivedStreak int
	authFailStreak   int
	closeOnce        sync.Once
	connMu           sync.Mutex
	reconnect        atomic.Bool
	authTerminal     atomic.Bool
}

// #35 ② thresholds: a session shorter than shortLivedThreshold counts against
// the streak; surviving stableLifetime resets it. Cooldown stacks from
// baseCooldown, capped at maxCooldown (syncthing uses 5min forced-redial cap).
const (
	shortLivedThreshold = 30 * time.Second
	stableLifetime      = 2 * time.Minute
	baseCooldown        = 60 * time.Second
	maxCooldown         = 5 * time.Minute
)

// reconnectCooldownFor returns the extra cooldown for the next reconnect
// after n consecutive short-lived sessions (#35 ②). <2 short lifetimes keep
// the normal backoff (a single network blip must not penalize recovery).
func reconnectCooldownFor(streak int) time.Duration {
	if streak < 2 {
		return 0
	}
	c := baseCooldown << (streak - 2) // 60s, 120s, 240s, …
	if c > maxCooldown || c <= 0 {
		return maxCooldown
	}
	return c
}

func newSignalingClient(cfg SignalingConfig) *signalingClient {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(discardWriter{}, nil))
	}
	sc := &signalingClient{
		cfg:    cfg,
		logger: logger.With(componentKey, "signal_client"),
	}
	if cfg.DeviceKeyPath != "" {
		sc.deviceKey = loadDeviceKey(logger, cfg.DeviceKeyPath)
	}
	sc.closeCh = make(chan struct{})
	sc.done = make(chan struct{})
	sc.reconnect.Store(true)
	return sc
}

// loadDeviceKey reads the optional Ed25519 device key (32B seed or 64B
// full key). An unreadable or mis-sized key leaves hellos unsigned
// (warned, never fatal).
func loadDeviceKey(logger *slog.Logger, path string) ed25519.PrivateKey {
	raw, err := os.ReadFile(path) //nolint:gosec // user-provided key path
	if err != nil {
		logger.Warn("device key unreadable; hellos will be unsigned", pathKey, path, errorKey, err)
		return nil
	}
	if len(raw) == ed25519.SeedSize {
		return ed25519.NewKeyFromSeed(raw)
	}
	if len(raw) == ed25519.PrivateKeySize {
		return ed25519.PrivateKey(raw)
	}
	logger.Warn("device key must be 32 raw bytes (seed) or 64 bytes (full key); hellos will be unsigned",
		pathKey, path, sizeKey, len(raw))
	return nil
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

// connect dials the signaling server WebSocket and returns the welcome message.
// It blocks until the hello handshake completes.
//
// maybeReconnectAfterReadError runs the read-loop tail after a
// connection error: sessions still in the reconnect ladder back off and
// redial unless the error was an auth-class close (that ladder is
// abandoned for good).
func (sc *signalingClient) maybeReconnectAfterReadError(err error, lifetime time.Duration) {
	if !sc.reconnect.Load() {
		return
	}
	if sc.authClassAbandoned(err) {
		sc.logger.Warn("reconnect ladder abandoned: auth-class close",
			reasonKey, err.Error(),
		)
		return
	}
	sc.logger.Info("reconnect scheduled",
		reasonKey, err.Error(),
		lifetimeSKey, lifetime.Seconds(),
		cooldownKey, sc.currentReconnectCooldown(),
	)
	sc.reconnectWithBackoff()
}

// dialTarget is the resolved signaling endpoint for one connect attempt.
type dialTarget struct {
	url        string
	tlsConfig  *tls.Config
	serverName string
}

// resolveDialTarget applies nearest-node discovery (#48) to the configured
// endpoint, DNS plan A included: when the platform publishes a signal_ip the
// client dials that address and presents the region domain as TLS SNI, so a
// node needs no per-node DNS record and still gets a valid certificate.
// Discovery is a PREFERRED endpoint only — every failure path keeps ServerURL
// with the caller's own TLS config (the #48 backward-compatibility rule).
func (sc *signalingClient) resolveDialTarget(ctx context.Context) dialTarget {
	fallback := dialTarget{url: sc.cfg.ServerURL, tlsConfig: sc.cfg.TLSConfig}
	if sc.cfg.NodesURL == "" {
		return fallback
	}
	ep := DiscoverBestEndpoint(ctx, sc.cfg.NodesURL, sc.logger)
	if ep.URL == "" {
		return fallback
	}
	target := dialTarget{url: ep.URL, tlsConfig: sc.cfg.TLSConfig, serverName: ep.ServerName}
	tlsCfg, tlsErr := withServerName(sc.cfg.TLSConfig, ep.ServerName)
	if tlsErr != nil {
		// The advertised URL stays usable (its host resolves to the region
		// domain); only the split dial is off the table.
		sc.logger.WarnContext(ctx, "node discovery: SNI override rejected, using advertised URL",
			serverNameKey, ep.ServerName, errKey, tlsErr)
		return target
	}
	target.tlsConfig = tlsCfg
	if ep.DialURL != "" && ep.DialURL != ep.URL {
		target.url = ep.DialURL
	}
	return target
}

// dialResolved resolves the dial target through discovery (an empty NodesURL
// or a failed discovery falls back to the configured URL), dials it with the
// DNS plan-A Host/SNI handling, and — probe race: the discovered node
// answered readyz but died before the dial — retries the configured URL
// straight once (#48: every failure path keeps ServerURL with the caller's
// own TLS config). connect() and every reconnect-ladder rung share this so a
// scaling event (a temporary node draining or expiring, #62) re-homes the
// device onto a surviving node without operator action.
func (sc *signalingClient) dialResolved(ctx context.Context) (*websocket.Conn, error) {
	target := sc.resolveDialTarget(ctx)
	dialer := &websocket.Dialer{
		TLSClientConfig:  target.tlsConfig,
		HandshakeTimeout: sc.cfg.handshakeTimeout(),
	}

	reqHeaders := http.Header{}
	if target.serverName != "" && target.url != sc.cfg.ServerURL {
		// DNS plan A: when dialing a bare signal_ip, the HTTP Upgrade Host
		// header must still carry the region domain so reverse proxies
		// (Caddy virtual hosts) match the region site block.
		reqHeaders.Set("Host", target.serverName)
	}
	conn, resp, err := dialer.DialContext(ctx, target.url, reqHeaders)
	if err == nil {
		_ = resp.Body.Close()
		return conn, nil
	}
	if resp != nil {
		_ = resp.Body.Close()
	}
	// The discovered node may be freshly dead (probe raced): one
	// straight retry on the configured URL before giving the rung up.
	// Restore the caller's TLS config — the discovered host's SNI is
	// meaningless for the configured fallback.
	dialer.TLSClientConfig = sc.cfg.TLSConfig
	conn, resp, err = dialer.DialContext(ctx, sc.cfg.ServerURL, http.Header{})
	if err != nil {
		return nil, fmt.Errorf("dial signaling: %w", err)
	}
	_ = resp.Body.Close()
	return conn, nil
}

func (sc *signalingClient) connect(ctx context.Context) (*Welcome, error) {
	conn, err := sc.dialResolved(ctx)
	if err != nil {
		return nil, err
	}

	sc.connMu.Lock()
	sc.conn = conn
	sc.connectedAt = time.Now()
	sc.lastWriteAt = sc.connectedAt // the hello itself is traffic
	sc.connMu.Unlock()

	// Send hello — the JWT is minted fresh when TokenFunc is set (#66):
	// server tokens are single-use, so the static config JWT is only the
	// first-connection credential. Signature and JWT MUST come from the
	// same token (deviceHelloSignature derives from this exact string).
	helloJWT := sc.currentJWT()
	hello := Hello{
		ProductID: sc.cfg.ProductID,
		PeerID:    sc.cfg.PeerID,
		Role:      sc.cfg.Role,
		JWT:       helloJWT,
		Signature: sc.deviceHelloSignature(helloJWT),
		Caps:      ClientCapabilities(),
	}
	helloData, err := Marshal(MessageTypeHello, hello)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("marshal hello: %w", err)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if writeErr := conn.WriteMessage(websocket.TextMessage, helloData); writeErr != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("send hello: %w", writeErr)
	}

	// Read welcome
	_ = conn.SetReadDeadline(time.Now().Add(sc.cfg.readTimeout()))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		_ = conn.Close()
		sc.noteNodeDrainingClose(err)
		if cls := classifyCloseError(err); cls != authCloseNone {
			sc.noteAuthClassClose(cls)
			return nil, fmt.Errorf("%w: server rejected hello: %w", ErrAuthFailed, err)
		}
		return nil, fmt.Errorf("read welcome: %w", err)
	}
	msg, err := ParseAndValidate(raw)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("parse welcome: %w", err)
	}
	if msg.Type != MessageTypeWelcome {
		// Check for error
		if msg.Type == MessageTypeError {
			var errMsg ErrorMsg
			if e := UnmarshalPayload(msg, &errMsg); e == nil {
				_ = conn.Close()
				return nil, fmt.Errorf("server error: %s: %s", errMsg.Code, errMsg.Message)
			}
		}
		_ = conn.Close()
		return nil, fmt.Errorf("expected welcome, got: %s", msg.Type)
	}
	var welcome Welcome
	if unmarshalErr := UnmarshalPayload(msg, &welcome); unmarshalErr != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("parse welcome payload: %w", unmarshalErr)
	}

	// recvLoop is started by the caller (Dial) via start() after wiring
	// onMessage/onClose callbacks, avoiding a nil-callback startup race.

	sc.connMu.Lock()
	sc.lastSessionID = welcome.SessionID
	sc.connMu.Unlock()

	sc.logger.InfoContext(ctx,
		"signaling connected",
		sessionIDKey, welcome.SessionID,
		peerIDKey, welcome.PeerID,
	)

	return &welcome, nil
}

// start launches the background read loop. It must be called exactly once,
// after onMessage/onClose are set.
func (sc *signalingClient) start() {
	go sc.recvLoop()
}

// noteNodeDrainingClose reacts to a node_draining handshake close (#163): the
// platform pulled this node from discovery (draining or expired), so the
// cached discovery answer is stale for up to nodeDiscoveryTTL. Drop it — the
// next rung re-discovers and lands on a node that still admits peers, instead
// of hammering one that just said "try elsewhere". Not an auth-class close:
// the credential was never looked at (the gate sits before JWT verification
// on purpose — a drain must not burn a single-use token).
func (sc *signalingClient) noteNodeDrainingClose(err error) {
	if !IsNodeDrainingClose(err) {
		return
	}
	invalidateEndpointCache(sc.cfg.NodesURL)
	sc.logger.Warn("signaling node is draining — discovery cache dropped", reasonKey, closeReasonNodeDraining)
}

// sendBytes writes raw bytes to the WebSocket connection.
func (sc *signalingClient) sendBytes(data []byte) error {
	// gorilla connections allow only one concurrent writer; hold connMu for
	// the whole write (also pins the conn against close() racing).
	sc.connMu.Lock()
	defer sc.connMu.Unlock()
	if sc.conn == nil {
		return errors.New("not connected")
	}
	_ = sc.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	err := sc.conn.WriteMessage(websocket.TextMessage, data)
	if err == nil {
		sc.lastWriteAt = time.Now() // #35 ①：真实流量已喂两端空闲计时器
	}
	return err
}

// recentWrite reports whether any message was written within the last half
// keepalive interval (#35 ①). Called by keepaliveLoop before sending a ping.
func (sc *signalingClient) recentWrite() bool {
	sc.connMu.Lock()
	defer sc.connMu.Unlock()
	if sc.lastWriteAt.IsZero() {
		return false
	}
	return time.Since(sc.lastWriteAt) < currentKeepaliveInterval()/2
}

// recordSessionLifetime folds a finished connection's lifetime into the
// short-lived streak (#35 ②). Long-lived sessions reset the streak so a
// recovered peer regains normal reconnect pace.
func (sc *signalingClient) recordSessionLifetime(d time.Duration) {
	sc.connMu.Lock()
	defer sc.connMu.Unlock()
	switch {
	case d >= stableLifetime:
		sc.shortLivedStreak = 0
	case d < shortLivedThreshold:
		sc.shortLivedStreak++
	}
}

// currentReconnectCooldown returns the cooldown to apply on the next
// reconnect (0 unless the short-lived streak has stacked up).
func (sc *signalingClient) currentReconnectCooldown() time.Duration {
	sc.connMu.Lock()
	defer sc.connMu.Unlock()
	return reconnectCooldownFor(sc.shortLivedStreak)
}

// send sends a message to the signaling server.
func (sc *signalingClient) send(data []byte) error {
	return sc.sendBytes(data)
}

// recvLoop reads messages from the WebSocket connection and dispatches them.
func (sc *signalingClient) recvLoop() {
	defer close(sc.done)
	conn := sc.conn
	kaDone := make(chan struct{})
	defer close(kaDone)
	go sc.keepaliveLoop(kaDone)

	for {
		_ = conn.SetReadDeadline(time.Now().Add(sc.cfg.readTimeout()))
		_, raw, err := conn.ReadMessage()
		if err != nil {
			// Check if we should reconnect
			if websocket.IsUnexpectedCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				sc.logger.Warn("signaling connection lost", errorKey, err)
			}
			// #35 ②：结算本次连接存活并打点重连原因（崩溃循环观测）。
			sc.connMu.Lock()
			sc.conn = nil
			lifetime := sc.lifetimeLocked()
			sc.connMu.Unlock()
			sc.recordSessionLifetime(lifetime)
			_ = conn.Close()
			sc.notifyClose(err)
			sc.maybeReconnectAfterReadError(err, lifetime)
			return
		}
		if sc.onMessage != nil {
			sc.onMessage(raw)
		}
	}
}

// keepaliveLoop sends app-level pings until the connection ends. The server
// echoes pong, so a single interval refreshes both the server's idle timer
// and this client's read deadline.
func (sc *signalingClient) keepaliveLoop(done <-chan struct{}) {
	ticker := time.NewTicker(currentKeepaliveInterval())
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-sc.closeCh:
			return
		case <-ticker.C:
			// #35 ①：半周期内有真实写入则跳过本次 ping——流量本身已喂
			// 两端空闲计时器（syncthing pingSender 同款语义）。
			if sc.recentWrite() {
				continue
			}
			out := Ping{Timestamp: time.Now().UnixMilli()}
			if sc.cfg.HeartbeatProvider != nil {
				out.Ext = sc.cfg.HeartbeatProvider()
			}
			ping, err := Marshal(MessageTypePing, out)
			if err != nil {
				return
			}
			if sc.sendBytes(ping) != nil {
				return // dead connection; recvLoop observes it too
			}
		}
	}
}

// reconnectWithBackoff attempts to reconnect with exponential backoff.
// It first tries to resume an existing session; if that fails, it falls
// back to a full hello handshake.
//
//nolint:funlen // complex reconnection logic
func (sc *signalingClient) reconnectWithBackoff() {
	baseDelay := 1 * time.Second
	maxDelay := 30 * time.Second

	for attempt := 0; ; attempt++ {
		select {
		case <-sc.closeCh:
			return
		default:
		}

		delay := reconnectDelay(attempt, baseDelay, maxDelay, sc.currentReconnectCooldown())
		sc.logger.Info("reconnecting", attemptKey, attempt+1, delayKey, delay)
		select {
		case <-sc.closeCh:
			return
		case <-time.After(delay):
		}

		if sc.reconnectAttempt(attempt) {
			return // reconnected (resume or full hello) or ladder abandoned
		}
	}
}

// reconnectDelay is one ladder step's backoff: exponential from baseDelay
// capped at maxDelay, raised to the short-lived-streak cooldown when that
// is higher (#35 ② — a single normal flash-cut keeps its fast recovery,
// only crash loops get throttled).
func reconnectDelay(attempt int, baseDelay, maxDelay, cooldown time.Duration) time.Duration {
	delay := time.Duration(math.Min(
		float64(baseDelay)*math.Pow(2, float64(attempt)),
		float64(maxDelay),
	))
	if cooldown > delay {
		return cooldown
	}
	return delay
}

// reconnectAttempt performs one ladder step: dial, optional resume, full
// hello. The dial goes through discovery (dialResolved), so a scaling event
// (#62) re-homes the device onto a surviving node instead of pinning it to
// the configured URL. Returns true when the ladder must stop (success or
// abandonment).
func (sc *signalingClient) reconnectAttempt(attempt int) bool {
	conn, err := sc.dialResolved(context.Background())
	if err != nil {
		sc.logger.Warn("reconnect dial failed", attemptKey, attempt+1, errorKey, err)
		return false
	}

	// ── Attempt session resume if we have a session ID ────────────
	if sc.lastSessionID != "" {
		resumed, rconn, rerr := sc.tryResumeOrRedial(conn, attempt)
		if rerr != nil {
			return false
		}
		if resumed {
			sc.fireOnReconnect()
			return true
		}
		conn = rconn
	}
	return sc.helloReconnect(conn)
}

// helloReconnect completes a full hello handshake on a live connection and
// installs it. Returns true when the ladder must stop: success, or a
// terminal auth verdict (#66 — mintable verdicts already re-minted by the
// caller's TokenFunc keep the ladder going).
func (sc *signalingClient) helloReconnect(conn *websocket.Conn) bool {
	if sc.authTerminal.Load() {
		sc.logger.Warn("reconnect ladder abandoned: auth-class close")
		return true
	}
	helloJWT := sc.currentJWT()
	hello := Hello{
		ProductID: sc.cfg.ProductID,
		PeerID:    sc.cfg.PeerID,
		Role:      sc.cfg.Role,
		JWT:       helloJWT,
		Signature: sc.deviceHelloSignature(helloJWT),
		Caps:      ClientCapabilities(),
	}
	helloData, err := Marshal(MessageTypeHello, hello)
	if err != nil {
		_ = conn.Close()
		return false
	}
	_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if writeErr := conn.WriteMessage(websocket.TextMessage, helloData); writeErr != nil {
		_ = conn.Close()
		return false
	}

	// Read welcome; an auth-class close triages the ladder (#66).
	msg, rerr := sc.readWelcomeOrClose(conn)
	if rerr != nil {
		var stop authLadderStop
		return errors.As(rerr, &stop)
	}
	var welcome Welcome
	if unmarshalErr := UnmarshalPayload(msg, &welcome); unmarshalErr != nil {
		_ = conn.Close()
		return false
	}

	sc.adoptReconnectedConn(conn, welcome.SessionID)
	sc.fireOnReconnect()
	go sc.recvLoop()
	return true
}

// adoptReconnectedConn installs a freshly handshaked connection for the
// recvLoop. Under connMu: close() snapshots sc.done under the same lock —
// an unlocked swap is a data race, and a stale snapshot would let close()
// return while the fresh recvLoop still runs.
func (sc *signalingClient) adoptReconnectedConn(conn *websocket.Conn, sessionID string) {
	sc.connMu.Lock()
	defer sc.connMu.Unlock()
	sc.conn = conn
	sc.lastSessionID = sessionID
	sc.done = make(chan struct{})
	sc.authFailStreak = 0
}

// fireOnReconnect notifies the application that the link recovered.
func (sc *signalingClient) fireOnReconnect() {
	sc.logger.Info("reconnected")
	if sc.onReconnect != nil {
		sc.onReconnect()
	}
}

// tryResume attempts to resume an existing session on a fresh WebSocket connection.
// It sends a signal_resume message and waits for a Welcome response with a 2-second
// deadline. Returns true if resume succeeded (the caller must NOT close the conn).
func (sc *signalingClient) tryResume(conn *websocket.Conn) bool {
	payload := SyncState{
		SessionID:   sc.lastSessionID,
		LastSeenSeq: sc.lastSeq,
		Caps:        ClientCapabilities(),
	}
	data, err := Marshal(MessageTypeSignalResume, payload)
	if err != nil {
		return false
	}
	_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if writeErr := conn.WriteMessage(websocket.TextMessage, data); writeErr != nil {
		return false
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, raw, readErr := conn.ReadMessage()
	if readErr != nil {
		return false
	}
	msg, parseErr := ParseAndValidate(raw)
	if parseErr != nil || msg.Type != MessageTypeWelcome {
		return false
	}
	var welcome Welcome
	if unmarshalErr := UnmarshalPayload(msg, &welcome); unmarshalErr != nil {
		return false
	}
	sc.connMu.Lock()
	sc.conn = conn
	sc.lastSessionID = welcome.SessionID
	sc.connMu.Unlock()
	sc.done = make(chan struct{})
	sc.logger.Info("resumed session", sessionIDKey, welcome.SessionID)
	go sc.recvLoop()
	return true
}

// close shuts down the signaling client.
func (sc *signalingClient) close() {
	sc.closeOnce.Do(func() {
		sc.reconnect.Store(false)
		close(sc.closeCh)
		sc.connMu.Lock()
		if sc.conn != nil {
			_ = sc.conn.WriteMessage(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
			_ = sc.conn.Close()
		}
		sc.connMu.Unlock()
	})
	// A reconnect already in flight when close() started may still swap
	// sc.done once (it checked sc.reconnect before close cleared it), so
	// snapshot under connMu and re-check after waiting: blocking on a stale,
	// already-closed channel would return while the fresh recvLoop runs.
	for {
		sc.connMu.Lock()
		done := sc.done
		sc.connMu.Unlock()
		<-done
		sc.connMu.Lock()
		latest := sc.done
		sc.connMu.Unlock()
		if latest == done {
			return
		}
	}
}

// deviceHelloSignature signs "<sub>:<jti>" — the identity-binding message the
// signal server verifies against the device record's registered public key —
// with the configured device key. The claims are read from the JWT's own
// payload (unverified locally; the server verifies the token signature).
// Returns "" when no key is configured or the payload is unreadable.
// currentJWT returns the JWT for the next hello (#66): TokenFunc mint when
// available (server tokens are single-use), static config JWT otherwise.
func (sc *signalingClient) currentJWT() string {
	if sc.cfg.TokenFunc == nil {
		return sc.cfg.JWT
	}
	fresh, err := sc.cfg.TokenFunc()
	if err != nil || fresh == "" {
		sc.logger.Warn("TokenFunc mint failed, falling back to static JWT", errorKey, err)
		return sc.cfg.JWT
	}
	return fresh
}

// noteAuthClassClose records an auth-class server verdict and decides whether
// the reconnect ladder must stop (#66). Terminal verdicts always stop.
// Mintable verdicts (token_expired / token_replayed) stop unless a TokenFunc
// can re-mint — and even then after maxAuthRemintFailures consecutive
// mint-and-fail cycles, so a persistently failing mint doesn't loop forever.
// The return value is "stop the ladder".
func (sc *signalingClient) noteAuthClassClose(cls authCloseClass) bool {
	sc.connMu.Lock()
	defer sc.connMu.Unlock()
	switch cls {
	case authCloseTerminal:
		sc.authTerminal.Store(true)
		return true
	case authCloseMintable:
		if sc.cfg.TokenFunc == nil {
			sc.authTerminal.Store(true)
			return true
		}
		sc.authFailStreak++
		if sc.authFailStreak >= maxAuthRemintFailures {
			sc.authTerminal.Store(true)
			return true
		}
		return false
	case authCloseNone:
		return false
	default:
		return false
	}
}

// maxAuthRemintFailures bounds mintable-verdict re-mint retries.
const maxAuthRemintFailures = 3

// deviceHelloSignature signs "<sub>:<jti>" OF THE TOKEN ACTUALLY CARRIED in
// the hello. It must be derived from the same token the JWT field carries —
// never read cfg.JWT directly: with TokenFunc set (#66) every hello mints a
// fresh single-use token while cfg.JWT keeps the stale static one, so a
// signature over cfg.JWT verifiles against the wrong jti server-side and the
// device is rejected with device_identity_failed (the 2026-11-12 nvr-c2cbab
// pattern: every TokenFunc-minted hello refused, only the rare mint-failure
// fallback to the static token connected).
func (sc *signalingClient) deviceHelloSignature(token string) string {
	if sc.deviceKey == nil || sc.cfg.Role != "device" {
		return ""
	}
	sub, jti, err := jwtSubjectAndJTI(token)
	if err != nil {
		sc.logger.Warn("device hello signature skipped: unreadable JWT payload", errorKey, err)
		return ""
	}
	sig := ed25519.Sign(sc.deviceKey, []byte(sub+":"+jti))
	return base64.StdEncoding.EncodeToString(sig)
}

// jwtSubjectAndJTI extracts the sub and jti claims from a JWT payload
// without verifying the signature (the server does that).
func jwtSubjectAndJTI(token string) (string, string, error) {
	parts := splitJWT(token)
	if len(parts) != 3 {
		return "", "", errors.New("malformed jwt")
	}
	payload := parts[1]
	if l := len(payload) % 4; l != 0 {
		payload += strings.Repeat("=", 4-l)
	}
	raw, err := base64.URLEncoding.DecodeString(payload)
	if err != nil {
		return "", "", fmt.Errorf("decode payload: %w", err)
	}
	var claims struct {
		Sub string `json:"sub"`
		Jti string `json:"jti"`
	}
	if unmarshalErr := json.Unmarshal(raw, &claims); unmarshalErr != nil {
		return "", "", fmt.Errorf("parse claims: %w", unmarshalErr)
	}
	if claims.Sub == "" || claims.Jti == "" {
		return "", "", errors.New("missing sub or jti claim")
	}
	return claims.Sub, claims.Jti, nil
}

// splitJWT splits a compact JWS into its three dot-separated segments.
func splitJWT(token string) []string {
	return strings.Split(token, ".")
}

// authLadderStop is the typed signal that readWelcomeOrClose wants the
// reconnect ladder terminated (terminal auth verdict).
type authLadderStop struct {
	reason string
}

func (authLadderStop) Error() string { return "ladder abandoned" }

// readWelcomeOrClose reads the welcome on a freshly dialed ladder
// connection. A non-nil error that is NOT authLadderStop means "retry the
// ladder"; authLadderStop means "abandon" (#66).
func (sc *signalingClient) readWelcomeOrClose(conn *websocket.Conn) (*Message, error) {
	_ = conn.SetReadDeadline(time.Now().Add(sc.cfg.readTimeout()))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		_ = conn.Close()
		// #163/#62: node_draining means this node just left discovery —
		// drop the cached answer so the next rung re-discovers onto one
		// that still admits peers (same treatment connect()'s welcome
		// path gives). Not auth-class: the drain gate sits before
		// credential verification, so nothing here burns a token.
		sc.noteNodeDrainingClose(err)
		if cls := classifyCloseError(err); cls != authCloseNone {
			if sc.noteAuthClassClose(cls) {
				sc.logger.Warn("reconnect ladder abandoned: auth-class close",
					reasonKey, err.Error())
				return nil, authLadderStop{reason: err.Error()}
			}
		}
		return nil, err
	}
	msg, err := ParseAndValidate(raw)
	if err != nil || msg.Type != MessageTypeWelcome {
		_ = conn.Close()
		return nil, errNotWelcome
	}
	return msg, nil
}

// errNotWelcome marks a ladder attempt whose answer was not a welcome.
var errNotWelcome = errors.New("signaling answer was not a welcome")

// tryResumeOrRedial attempts signal_resume on a freshly dialed connection;
// when the resume is rejected (single-use window miss) it redials — again
// through discovery (dialResolved), keeping the whole ladder scaling-aware —
// for a full hello. Returns (resumed=true, liveConn) on resume success,
// (false, redialedConn) for the hello path, or an error when both dials
// failed and the ladder should advance to the next attempt.
func (sc *signalingClient) tryResumeOrRedial(
	conn *websocket.Conn, attempt int,
) (bool, *websocket.Conn, error) {
	if sc.tryResume(conn) {
		return true, conn, nil
	}
	// Resume rejected — the server closed the connection after the failed
	// attempt, so redial for a full hello instead of retrying resume
	// forever (the resume window is single-use).
	sc.logger.Debug("resume failed, falling back to full handshake")
	_ = conn.Close()
	redialed, err := sc.dialResolved(context.Background())
	if err != nil {
		sc.logger.Warn("reconnect dial failed", attemptKey, attempt+1, errorKey, err)
		return false, nil, err
	}
	return false, redialed, nil
}

// authClassAbandoned classifies a connection-loss error and records the
// verdict: true means the ladder must stop (#66 — terminal verdict, or a
// mintable one past the re-mint budget / without a TokenFunc).
func (sc *signalingClient) authClassAbandoned(err error) bool {
	cls := classifyCloseError(err)
	return cls != authCloseNone && sc.noteAuthClassClose(cls)
}

// lifetimeLocked returns the age of the connection being torn down; the
// caller holds connMu (zero connectedAt counts as never-lived).
func (sc *signalingClient) lifetimeLocked() time.Duration {
	if sc.connectedAt.IsZero() {
		return 0
	}
	return time.Since(sc.connectedAt)
}

// notifyClose fires the OnDisconnect callback when registered.
func (sc *signalingClient) notifyClose(err error) {
	if cb := sc.onClose; cb != nil {
		cb(err)
	}
}
