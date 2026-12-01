package camerasapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeBatchExec records per-camera state and can fail specific ids on demand.
type fakeBatchExec struct {
	mu        sync.Mutex
	exists    map[string]bool
	recording map[string]bool
	fail      map[string]error
	inFlight  atomic.Int32
	maxSeen   atomic.Int32
	delay     time.Duration
	calls     atomic.Int32
}

func newFakeBatchExec(ids ...string) *fakeBatchExec {
	f := &fakeBatchExec{exists: map[string]bool{}, recording: map[string]bool{}, fail: map[string]error{}}
	for _, id := range ids {
		f.exists[id] = true
		f.recording[id] = true
	}
	return f
}

func (f *fakeBatchExec) Exists(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.exists[id]
}

func (f *fakeBatchExec) Recording(id string) (bool, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.recording[id], "continuous", f.exists[id]
}

func (f *fakeBatchExec) step(id string) error {
	f.calls.Add(1)
	n := f.inFlight.Add(1)
	for {
		old := f.maxSeen.Load()
		if n <= old || f.maxSeen.CompareAndSwap(old, n) {
			break
		}
	}
	defer f.inFlight.Add(-1)
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fail[id]
}

func (f *fakeBatchExec) Start(_ context.Context, id string) error { return f.step(id) }
func (f *fakeBatchExec) Stop(_ context.Context, id string) error  { return f.step(id) }
func (f *fakeBatchExec) SetRecording(_ context.Context, id string, on bool) error {
	if err := f.step(id); err != nil {
		return err
	}
	f.mu.Lock()
	f.recording[id] = on
	f.mu.Unlock()
	return nil
}

func (f *fakeBatchExec) SetRecordingMode(_ context.Context, id, _ string) error {
	return f.step(id)
}
func (f *fakeBatchExec) Archive(_ context.Context, id string) error { return f.step(id) }
func (f *fakeBatchExec) SetStorageRoot(_ context.Context, id, _ string) error {
	return f.step(id)
}

type batchHarness struct {
	srv *server
	h   http.Handler
}

func newBatchHarness(exec BatchExec, concurrency int) *batchHarness {
	srv := &server{deps: Deps{BatchConcurrency: concurrency}}
	srv.batch = newBatchManager(exec, concurrency)
	r := chi.NewRouter()
	r.Post("/api/cameras/batch", srv.handleBatchCameras)
	r.Get("/api/cameras/batch/{job_id}", srv.handleBatchJob)
	return &batchHarness{srv: srv, h: r}
}

func (h *batchHarness) post(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/cameras/batch", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.h.ServeHTTP(rr, req)
	return rr
}

func (h *batchHarness) wait(t *testing.T, jobID string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		req := httptest.NewRequest(http.MethodGet, "/api/cameras/batch/"+jobID, nil)
		rr := httptest.NewRecorder()
		h.h.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)
		var view map[string]any
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &view))
		if done, _ := view["complete"].(bool); done {
			return view
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job %s did not complete", jobID)
	return nil
}

func itemsByID(t *testing.T, view map[string]any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	raw, ok := view["items"].([]any)
	require.True(t, ok)
	for _, it := range raw {
		m := it.(map[string]any)
		out[m["id"].(string)] = m
	}
	return out
}

func TestBatchPartialFailureAndUnknownIDs(t *testing.T) {
	exec := newFakeBatchExec("cam-a", "cam-b", "cam-c")
	exec.fail["cam-b"] = fmt.Errorf("boom")
	h := newBatchHarness(exec, 2)

	rr := h.post(t, `{"action":"recording_off","ids":["cam-a","cam-b","cam-c","missing","cam-a"]}`)
	require.Equal(t, http.StatusAccepted, rr.Code, rr.Body.String())
	var accepted struct {
		JobID    string              `json:"job_id"`
		Accepted []string            `json:"accepted"`
		Rejected []map[string]string `json:"rejected"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &accepted))
	assert.Equal(t, []string{"cam-a", "cam-b", "cam-c"}, accepted.Accepted)
	require.Len(t, accepted.Rejected, 1)
	assert.Equal(t, "missing", accepted.Rejected[0]["id"])

	items := itemsByID(t, h.wait(t, accepted.JobID))
	assert.Equal(t, "ok", items["cam-a"]["status"])
	assert.Equal(t, "failed", items["cam-b"]["status"])
	assert.Contains(t, items["cam-b"]["error"], "boom")
	assert.Equal(t, "ok", items["cam-c"]["status"])
}

func TestBatchIdempotentSkips(t *testing.T) {
	exec := newFakeBatchExec("cam-on")
	exec.recording["cam-off"] = false
	exec.exists["cam-off"] = true
	h := newBatchHarness(exec, 2)

	rr := h.post(t, `{"action":"recording_on","ids":["cam-on","cam-off"]}`)
	require.Equal(t, http.StatusAccepted, rr.Code)
	var accepted struct {
		JobID string `json:"job_id"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &accepted))
	items := itemsByID(t, h.wait(t, accepted.JobID))
	assert.Equal(t, "skipped", items["cam-on"]["status"], "already recording")
	assert.Equal(t, "ok", items["cam-off"]["status"])
	assert.Equal(t, int32(1), exec.calls.Load(), "skipped camera must not touch the recorder")
}

func TestBatchConcurrencyIsBounded(t *testing.T) {
	ids := []string{"c1", "c2", "c3", "c4", "c5", "c6"}
	exec := newFakeBatchExec(ids...)
	exec.delay = 25 * time.Millisecond
	h := newBatchHarness(exec, 2)

	body := fmt.Sprintf(`{"action":"enable","ids":["%s"]}`, strings.Join(ids, `","`))
	rr := h.post(t, body)
	require.Equal(t, http.StatusAccepted, rr.Code)
	var accepted struct {
		JobID string `json:"job_id"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &accepted))
	view := h.wait(t, accepted.JobID)
	assert.Equal(t, float64(len(ids)), view["done"])
	assert.LessOrEqual(t, exec.maxSeen.Load(), int32(2), "concurrency cap must hold")
}

func TestBatchRejections(t *testing.T) {
	exec := newFakeBatchExec("cam-a")
	h := newBatchHarness(exec, 2)

	assert.Equal(t, http.StatusBadRequest, h.post(t, `{"action":"disable","ids":[]}`).Code)
	assert.Equal(t, http.StatusBadRequest, h.post(t, `{"action":"nuke","ids":["cam-a"]}`).Code)
	assert.Equal(t, http.StatusBadRequest, h.post(t, `{"action":"storage_root","ids":["cam-a"]}`).Code)
	assert.Equal(t, http.StatusBadRequest, h.post(t, `{"action":"recording_mode","ids":["cam-a"],"params":{"mode":"warp"}}`).Code)
	assert.Equal(t, http.StatusBadRequest, h.post(t, `{"action":"disable","ids":["nope"]}`).Code, "all unknown -> 400")

	many := make([]string, 0, batchMaxIDs+1)
	for i := 0; i <= batchMaxIDs; i++ {
		id := fmt.Sprintf("cam-%03d", i)
		exec.exists[id] = true
		many = append(many, id)
	}
	body := fmt.Sprintf(`{"action":"disable","ids":["%s"]}`, strings.Join(many, `","`))
	assert.Equal(t, http.StatusBadRequest, h.post(t, body).Code)
}

func TestBatchJobNotFound(t *testing.T) {
	h := newBatchHarness(newFakeBatchExec(), 2)
	req := httptest.NewRequest(http.MethodGet, "/api/cameras/batch/job-missing", nil)
	rr := httptest.NewRecorder()
	h.h.ServeHTTP(rr, req)
	assert.Equal(t, http.StatusNotFound, rr.Code)
}
