package camerasapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/camera"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/go-chi/chi/v5"
)

// Batch camera operations (#1225). One request applies the same action to N
// cameras, asynchronously and with a bounded number of concurrent recorder
// restarts: relaunching twenty recorders at once is a real load spike.
const (
	batchMaxIDs        = 200
	batchDefaultConc   = 2
	batchMaxConc       = 8
	batchRetainJobs    = 32
	batchItemTimeout   = 60 * time.Second
	batchStatusPending = "pending"
	batchStatusRunning = "running"
	batchStatusOK      = "ok"
	batchStatusFailed  = "failed"
	batchStatusSkipped = "skipped"
)

// errAlreadyInState lets an executor report idempotent no-ops (already
// running/stopped/recording) so the item is marked skipped instead of failed.
var errAlreadyInState = errors.New("already in the requested state")

// BatchExec abstracts the per-camera operations so the queue/limits/partial
// failure semantics are testable without a real camera manager.
type BatchExec interface {
	Exists(id string) bool
	Recording(id string) (enabled bool, mode string, ok bool)
	Start(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	SetRecording(ctx context.Context, id string, enabled bool) error
	SetRecordingMode(ctx context.Context, id, mode string) error
	Archive(ctx context.Context, id string) error
	SetStorageRoot(ctx context.Context, id, root string) error
}

// cameraBatchExec is the production executor over the camera manager and the
// storage root registry.
type cameraBatchExec struct {
	cm    *camera.CameraManager
	store *storage.Manager
	cfg   *config.Config
}

func (e cameraBatchExec) Exists(id string) bool {
	return e.cm != nil && e.cm.GetCameraConfig(id) != nil
}

func (e cameraBatchExec) Recording(id string) (bool, string, bool) {
	if e.cm == nil {
		return false, "", false
	}
	c := e.cm.GetCameraConfig(id)
	if c == nil {
		return false, "", false
	}
	return e.cfg.RecordingGate(c.RecordingEnabled), c.RecordingMode, true
}

func (e cameraBatchExec) Start(ctx context.Context, id string) error {
	if err := e.cm.StartCamera(ctx, id); err != nil {
		var running *model.CameraAlreadyRunningError
		if errors.As(err, &running) {
			return errAlreadyInState
		}
		return err
	}
	return nil
}

func (e cameraBatchExec) Stop(ctx context.Context, id string) error {
	if err := e.cm.StopCamera(ctx, id); err != nil {
		if strings.Contains(err.Error(), "not found") {
			return errAlreadyInState
		}
		return err
	}
	return nil
}

func (e cameraBatchExec) SetRecording(ctx context.Context, id string, enabled bool) error {
	_, err := e.cm.UpdateCamera(ctx, id, camera.CameraUpdate{RecordingEnabled: &enabled})
	return err
}

func (e cameraBatchExec) SetRecordingMode(ctx context.Context, id, mode string) error {
	_, err := e.cm.UpdateCamera(ctx, id, camera.CameraUpdate{RecordingMode: &mode})
	return err
}

func (e cameraBatchExec) Archive(ctx context.Context, id string) error {
	return e.cm.ArchiveCamera(ctx, id)
}

func (e cameraBatchExec) SetStorageRoot(_ context.Context, id, root string) error {
	if e.store == nil {
		return errors.New("storage manager not available")
	}
	e.store.SetCameraRoot(id, root)
	return nil
}

type batchItem struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type batchJob struct {
	ID      string
	Action  string
	Items   []batchItem
	Created time.Time

	mu   sync.Mutex
	done int
}

func (j *batchJob) set(i int, status, errMsg string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	terminal := func(s string) bool {
		return s == batchStatusOK || s == batchStatusFailed || s == batchStatusSkipped
	}
	// Count completion exactly once: on the transition into a terminal state.
	if terminal(status) && !terminal(j.Items[i].Status) {
		j.done++
	}
	j.Items[i].Status = status
	j.Items[i].Error = errMsg
}

func (j *batchJob) snapshot() map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	items := make([]batchItem, len(j.Items))
	copy(items, j.Items)
	return map[string]any{
		"job_id":   j.ID,
		"action":   j.Action,
		"total":    len(items),
		"done":     j.done,
		"items":    items,
		"complete": j.done == len(items),
	}
}

type batchManager struct {
	exec        BatchExec
	concurrency int

	mu    sync.Mutex
	jobs  map[string]*batchJob
	order []string
}

func newBatchManager(exec BatchExec, concurrency int) *batchManager {
	if concurrency <= 0 {
		concurrency = batchDefaultConc
	}
	if concurrency > batchMaxConc {
		concurrency = batchMaxConc
	}
	return &batchManager{exec: exec, concurrency: concurrency, jobs: make(map[string]*batchJob)}
}

func newBatchID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("job-%d", time.Now().UnixNano())
	}
	return "job-" + hex.EncodeToString(b)
}

// submit queues a job and returns its id. Callers have already validated the
// ids and action, so every queued item is expected to run.
func (m *batchManager) submit(action, mode, root string, ids []string) string {
	items := make([]batchItem, len(ids))
	for i, id := range ids {
		items[i] = batchItem{ID: id, Status: batchStatusPending}
	}
	job := &batchJob{ID: newBatchID(), Action: action, Items: items, Created: time.Now()}
	m.mu.Lock()
	m.jobs[job.ID] = job
	m.order = append(m.order, job.ID)
	for len(m.order) > batchRetainJobs {
		delete(m.jobs, m.order[0])
		m.order = m.order[1:]
	}
	m.mu.Unlock()
	go m.run(job, mode, root)
	return job.ID
}

func (m *batchManager) get(id string) (map[string]any, bool) {
	m.mu.Lock()
	job, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return nil, false
	}
	return job.snapshot(), true
}

// run executes items with at most m.concurrency in flight, preserving item
// order in the report while allowing out-of-order completion.
func (m *batchManager) run(job *batchJob, mode, root string) {
	indexes := make(chan int)
	var wg sync.WaitGroup
	workers := m.concurrency
	if workers > len(job.Items) {
		workers = len(job.Items)
	}
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range indexes {
				job.set(i, batchStatusRunning, "")
				ctx, cancel := context.WithTimeout(context.Background(), batchItemTimeout)
				err := m.execute(ctx, job.Action, job.Items[i].ID, mode, root)
				cancel()
				switch {
				case errors.Is(err, errAlreadyInState):
					job.set(i, batchStatusSkipped, "")
				case err != nil:
					job.set(i, batchStatusFailed, err.Error())
				default:
					job.set(i, batchStatusOK, "")
				}
			}
		}()
	}
	for i := range job.Items {
		indexes <- i
	}
	close(indexes)
	wg.Wait()
}

func (m *batchManager) execute(ctx context.Context, action, id, mode, root string) error {
	switch action {
	case "enable":
		return m.exec.Start(ctx, id)
	case "disable":
		return m.exec.Stop(ctx, id)
	case "recording_on":
		if on, _, ok := m.exec.Recording(id); ok && on {
			return errAlreadyInState
		}
		return m.exec.SetRecording(ctx, id, true)
	case "recording_off":
		if on, _, ok := m.exec.Recording(id); ok && !on {
			return errAlreadyInState
		}
		return m.exec.SetRecording(ctx, id, false)
	case "recording_mode":
		return m.exec.SetRecordingMode(ctx, id, mode)
	case "archive":
		return m.exec.Archive(ctx, id)
	case "storage_root":
		return m.exec.SetStorageRoot(ctx, id, root)
	default:
		return fmt.Errorf("unknown action %q", action)
	}
}

type batchRequest struct {
	Action string         `json:"action"`
	IDs    []string       `json:"ids"`
	Params map[string]any `json:"params"`
}

func validBatchAction(a string) bool {
	switch a {
	case "enable", "disable", "recording_on", "recording_off", "archive", "storage_root", "recording_mode":
		return true
	}
	return false
}

// handleBatchCameras validates everything synchronously (unknown ids and bad
// params are rejected before anything runs) and queues the accepted subset.
func (s *server) handleBatchCameras(w http.ResponseWriter, r *http.Request) {
	var req batchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !validBatchAction(req.Action) {
		WriteError(w, http.StatusBadRequest, "unknown action")
		return
	}
	if len(req.IDs) == 0 {
		WriteError(w, http.StatusBadRequest, "ids is required")
		return
	}
	mode := ""
	root := ""
	switch req.Action {
	case "recording_mode":
		mode, _ = req.Params["mode"].(string)
		if err := config.ValidateCameraRecordingMode(config.CameraConfig{RecordingMode: mode}); err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
	case "storage_root":
		root, _ = req.Params["root"].(string)
		if strings.TrimSpace(root) == "" {
			WriteError(w, http.StatusBadRequest, "params.root is required")
			return
		}
	}
	mgr := s.batchManager()
	if mgr == nil {
		WriteError(w, http.StatusServiceUnavailable, "camera batch operations not available")
		return
	}
	seen := make(map[string]bool, len(req.IDs))
	accepted := make([]string, 0, len(req.IDs))
	rejected := make([]map[string]string, 0)
	for _, id := range req.IDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if !mgr.exec.Exists(id) {
			rejected = append(rejected, map[string]string{"id": id, "reason": "camera not found"})
			continue
		}
		accepted = append(accepted, id)
	}
	if len(accepted) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"accepted": []string{}, "rejected": rejected})
		return
	}
	if len(accepted) > batchMaxIDs {
		WriteError(w, http.StatusBadRequest, fmt.Sprintf("too many cameras in one batch (max %d)", batchMaxIDs))
		return
	}
	jobID := mgr.submit(req.Action, mode, root, accepted)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"job_id":   jobID,
		"accepted": accepted,
		"rejected": rejected,
	})
}

func (s *server) handleBatchJob(w http.ResponseWriter, r *http.Request) {
	mgr := s.batchManager()
	if mgr == nil {
		WriteError(w, http.StatusServiceUnavailable, "camera batch operations not available")
		return
	}
	view, ok := mgr.get(chi.URLParam(r, "job_id"))
	if !ok {
		WriteError(w, http.StatusNotFound, "job not found")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// batchManager is created lazily so domains without a camera manager (unit
// tests, degraded boots) keep working.
func (s *server) batchManager() *batchManager {
	if s.batch != nil {
		return s.batch
	}
	if s.deps.Cam == nil {
		return nil
	}
	s.batchOnce.Do(func() {
		s.batch = newBatchManager(cameraBatchExec{cm: s.deps.Cam, store: s.deps.Store, cfg: s.deps.Config}, s.deps.BatchConcurrency)
	})
	return s.batch
}
