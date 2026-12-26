package camerasapi

import (
	"context"
	"net/http"
	"path/filepath"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
)

// handleCleanupCandidates previews the cameras that the manual one-click
// cleanup would permanently delete: never activated AND zero recording rows
// (archived cameras are included). No mutation happens here.
func (s *server) handleCleanupCandidates(w http.ResponseWriter, r *http.Request) {
	cands, err := s.deps.DB.ListUnusedCameraCandidates(r.Context())
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "failed to list cleanup candidates")
		return
	}
	if cands == nil {
		cands = []storage.UnusedCameraCandidate{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count":   len(cands),
		"cameras": cands,
	})
}

// handleCleanupUnused permanently deletes all never-activated, recording-less
// cameras. Candidates are recomputed at execution time (not taken from the
// client) so a camera activated or recorded since the preview is preserved.
// This is strictly manual (admin-only via RBAC) — no timer or background job.
func (s *server) handleCleanupUnused(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cands, err := s.deps.DB.ListUnusedCameraCandidates(ctx)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "failed to list cleanup candidates")
		return
	}
	deleted := make([]string, 0, len(cands))
	failed := make([]map[string]string, 0)
	for _, c := range cands {
		if err := s.deleteUnusedCamera(ctx, c); err != nil {
			logger.Warn("manual unused camera cleanup failed", "camera_id", c.ID, "error", err)
			failed = append(failed, map[string]string{"id": c.ID, "reason": err.Error()})
			continue
		}
		deleted = append(deleted, c.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": len(deleted),
		"failed":  len(failed),
		"ids":     deleted,
		"errors":  failed,
	})
}

// deleteUnusedCamera removes config + runtime state first, then the DB row.
// If config removal fails we leave the DB row intact to avoid a reboot
// re-creating the camera from persisted YAML.
func (s *server) deleteUnusedCamera(ctx context.Context, c storage.UnusedCameraCandidate) error {
	if s.deps.Cam != nil && s.deps.Cam.GetCameraConfig(c.ID) != nil {
		if err := s.deps.Cam.RemoveCamera(ctx, c.ID); err != nil {
			return err
		}
	}
	if err := s.deps.DB.DeleteCameraRow(ctx, c.ID); err != nil {
		return err
	}
	if s.deps.MergeScheduler != nil {
		s.deps.MergeScheduler.Remove(c.ID)
	}
	// Best-effort removal of any leftover segment directory. The ID comes from
	// the DB, but guard against path traversal before joining with storage roots.
	if s.deps.Store != nil && filepath.Base(c.ID) == c.ID && c.ID != "." && c.ID != ".." {
		if err := s.deps.Store.DeleteCameraDir(c.ID); err != nil {
			logger.Warn("failed to remove unused camera directory", "camera_id", c.ID, "error", err)
		}
	}
	return nil
}
