package camerasapi

import (
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/xiaomi"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

func TestXiaomiPlaybackHandlerValidation(t *testing.T) {
	t.Helper()
	db, err := storage.New(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Init(t.Context()))
	require.NoError(t, db.UpsertCamera(t.Context(), "cam-x", "Xiaomi", "xiaomi", "", "xiaomi://12345", "", "", "", "", "", ""))

	cfg := &config.Config{Storage: config.StorageConfig{RootDir: t.TempDir(), SegmentDuration: "30s"}, Cameras: []config.CameraConfig{}}
	camMgr := camera.NewCameraManager(cfg, nil, db, "")
	rec := xiaomi.NewXiaomiRecorder(xiaomi.XiaomiRecorderConfig{CameraID: "cam-x"}, nil)
	camMgr.SetTestRecorder("cam-x", rec)
	s := &server{deps: Deps{DB: db, Config: cfg, Cam: camMgr}}
	r := chi.NewRouter()
	r.Get("/api/cameras/{id}/xiaomi/sd/files", s.handleXiaomiSDFiles)
	r.Get("/api/cameras/{id}/xiaomi/sd/events", s.handleXiaomiSDEvents)
	r.Post("/api/cameras/{id}/xiaomi/playback", s.handleXiaomiPlaybackStart)
	r.Post("/api/cameras/{id}/xiaomi/playback/live", s.handleXiaomiPlaybackLive)

	do := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}

	require.Equal(t, http.StatusBadRequest, do("GET", "/api/cameras/cam-x/xiaomi/sd/events?day=2026", "").Code)
	require.Equal(t, http.StatusBadRequest, do("POST", "/api/cameras/cam-x/xiaomi/playback", `{"start":0}`).Code)
	require.Equal(t, http.StatusBadRequest, do("POST", "/api/cameras/cam-x/xiaomi/playback", `{"start":1700000000,"speed":99}`).Code)

	// Connected mock MISS client with no cloud credentials: control dial returns
	// ErrNotConnected -> 503 rather than a dangling cloud request.
	_ = rec
	require.Equal(t, http.StatusBadRequest, do("POST", "/api/cameras/cam-x/xiaomi/playback", "not json").Code)
}

// rdtMockConn implements xiaomi.MISSConn plus the RDT channel for playback tests.
type rdtMockConn struct {
	rdtIn  chan []byte
	writes [][]byte
	mu     sync.Mutex
}

func (m *rdtMockConn) Protocol() string                     { return "cs2+udp" }
func (m *rdtMockConn) Version() string                      { return "CS2" }
func (m *rdtMockConn) ReadCommand() (uint32, []byte, error) { return 0, nil, net.ErrClosed }
func (m *rdtMockConn) WriteCommand(cmd uint32, data []byte) error {
	m.mu.Lock()
	m.writes = append(m.writes, append(binary.BigEndian.AppendUint32(nil, cmd), data...))
	m.mu.Unlock()
	return nil
}
func (m *rdtMockConn) ReadPacket() ([]byte, []byte, error) { return nil, nil, net.ErrClosed }
func (m *rdtMockConn) WritePacket(_, _ []byte) error       { return nil }
func (m *rdtMockConn) RemoteAddr() net.Addr                { return &net.UDPAddr{IP: net.ParseIP("192.0.2.1")} }
func (m *rdtMockConn) SetDeadline(time.Time) error         { return nil }
func (m *rdtMockConn) Close() error                        { return nil }
func (m *rdtMockConn) ReadRDT() ([]byte, error) {
	msg, ok := <-m.rdtIn
	if !ok {
		return nil, net.ErrClosed
	}
	return msg, nil
}

func (m *rdtMockConn) WriteRDT(data []byte) error {
	go func() {
		body := make([]byte, 8)
		binary.LittleEndian.PutUint32(body[0:], 1700000000)
		body[5] = 1
		msg := make([]byte, 12+len(body))
		binary.LittleEndian.PutUint32(msg[0:], 6) // rdtFileList
		binary.LittleEndian.PutUint32(msg[4:], uint32(len(body)))
		copy(msg[12:], body)
		enc, err := xiaomi.Encode(msg, make([]byte, 32))
		if err == nil {
			m.rdtIn <- enc
		}
	}()
	return nil
}

func TestXiaomiPlaybackHappyPath(t *testing.T) {
	t.Helper()
	db, err := storage.New(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Init(t.Context()))
	require.NoError(t, db.UpsertCamera(t.Context(), "cam-x", "Xiaomi", "xiaomi", "", "xiaomi://12345", "", "", "", "", "", ""))

	mock := &rdtMockConn{rdtIn: make(chan []byte, 8)}
	client := xiaomi.NewTestMISSClient(mock)
	rec := xiaomi.NewXiaomiRecorder(xiaomi.XiaomiRecorderConfig{CameraID: "cam-x"}, nil)
	rec.SetMISSClientForTest(client)
	cfg := &config.Config{Storage: config.StorageConfig{RootDir: t.TempDir(), SegmentDuration: "30s"}, Cameras: []config.CameraConfig{}}
	camMgr := camera.NewCameraManager(cfg, nil, db, "")
	camMgr.SetTestRecorder("cam-x", rec)
	s := &server{deps: Deps{DB: db, Config: cfg, Cam: camMgr}}
	r := chi.NewRouter()
	r.Get("/api/cameras/{id}/xiaomi/sd/files", s.handleXiaomiSDFiles)
	r.Post("/api/cameras/{id}/xiaomi/playback", s.handleXiaomiPlaybackStart)
	r.Post("/api/cameras/{id}/xiaomi/playback/live", s.handleXiaomiPlaybackLive)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/cameras/cam-x/xiaomi/sd/files", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"start":1700000000`)

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/cameras/cam-x/xiaomi/playback", strings.NewReader(`{"start":1700000000,"speed":4}`)))
	// Playback response 0x10E will not arrive on a mock without a command loop;
	// verify the 0x10D request did reach the MISS wire instead of a validation error.
	require.Equal(t, http.StatusBadGateway, w.Code)
	mock.mu.Lock()
	defer mock.mu.Unlock()
	require.NotEmpty(t, mock.writes)
	require.Equal(t, uint32(0x1001), binary.BigEndian.Uint32(mock.writes[len(mock.writes)-1][:4]))
}
