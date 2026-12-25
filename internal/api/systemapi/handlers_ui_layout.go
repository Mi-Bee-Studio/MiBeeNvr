package systemapi

// handlers_ui_layout.go — GET/PUT /api/ui/layout (#1207).
//
// The surveillance wall ("监控大屏") normally keeps its camera selection,
// ordering, photo-wall settings and saved presets in the browser's
// localStorage. This endpoint offers the optional NVR-side source: one global
// document per device, shared by every browser, persisted in the generic
// ui_state KV table.
//
// The document is opaque JSON at the storage layer; this file owns the
// contract (shape + bounds) so a hand-edited or stale-client payload can never
// poison the shared layout. Concurrency is deliberately last-write-wins — no
// revision/409 machinery (user-ruled 2026-11-29).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// uiLayoutKey is the ui_state row key holding the wall document.
	uiLayoutKey = "surveillance.layout"

	// maxUILayoutBytes bounds the whole PUT body (the document is a few KB in
	// practice; presets are capped at three).
	maxUILayoutBytes = 64 * 1024

	maxUILayoutCameras      = 64
	maxUILayoutCameraIDLen  = 128
	maxUILayoutGridCameras  = 64
	maxUILayoutRotationSecs = 86400
	maxUILayoutPresets      = 3
	maxUILayoutPresetName   = 32
	maxUILayoutTemplateID   = 64
	maxUILayoutPresetIDLen  = 64
)

// uiLayoutPreset mirrors web/src/lib/wall-presets.ts WallPreset. IDs and
// savedAt are client-generated; the server only bounds them.
type uiLayoutPreset struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	CameraIDs      []string `json:"cameraIds"`
	MaxGridCameras int      `json:"maxGridCameras"`
	PhotoWall      bool     `json:"photoWall"`
	RotationSecs   int      `json:"rotationSecs"`
	WallTemplateID string   `json:"wallTemplateId"`
	SavedAt        int64    `json:"savedAt"`
}

// uiLayoutDoc is the shared wall document.
type uiLayoutDoc struct {
	CameraIDs      []string         `json:"cameraIds"`
	MaxGridCameras int              `json:"maxGridCameras"`
	PhotoWall      bool             `json:"photoWall"`
	RotationSecs   int              `json:"rotationSecs"`
	WallTemplateID string           `json:"wallTemplateId"`
	Presets        []uiLayoutPreset `json:"presets"`
	// Classic-grid form (#1455): "classic" (default) | "uniform" | "stack".
	// Opaque to this handler — the client normalizes; unknown values are
	// passed through untouched and fall back client-side.
	ClassicLayout string `json:"classicLayout,omitempty"`
	// Strict slots (#1455): keep tier geometry with placeholder tiles.
	StrictSlots bool `json:"strictSlots,omitempty"`
}

type uiLayoutResponse struct {
	Layout    *uiLayoutDoc `json:"layout"`
	UpdatedAt string       `json:"updated_at"`
}

var errUILayoutTrailingData = errors.New("invalid request body")

func (s *server) handleGetUILayout(w http.ResponseWriter, r *http.Request) {
	if s.deps.DB == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}

	raw, updatedAt, found, err := s.deps.DB.GetUIState(r.Context(), uiLayoutKey)
	if err != nil {
		logger.Error("failed to read UI layout", "error", err)
		WriteError(w, http.StatusInternalServerError, "failed to read layout")
		return
	}

	resp := uiLayoutResponse{}
	if found {
		var doc uiLayoutDoc
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			// A corrupt row must not brick the wall: report an empty state so
			// the client falls back to its local copy and can re-save.
			logger.Warn("stored UI layout is not valid JSON; ignoring", "error", err)
		} else {
			resp.Layout = &doc
			resp.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *server) handlePutUILayout(w http.ResponseWriter, r *http.Request) {
	if s.deps.DB == nil {
		WriteError(w, http.StatusInternalServerError, "database not available")
		return
	}

	doc, err := decodeUILayoutBody(w, r)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			WriteError(w, http.StatusRequestEntityTooLarge, "layout document too large")
			return
		}
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	doc, err = normalizeUILayout(doc)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	raw, err := json.Marshal(doc)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "failed to encode layout")
		return
	}
	updatedAt, err := s.deps.DB.SetUIState(r.Context(), uiLayoutKey, string(raw))
	if err != nil {
		logger.Error("failed to save UI layout", "error", err)
		WriteError(w, http.StatusInternalServerError, "failed to save layout")
		return
	}

	writeJSON(w, http.StatusOK, uiLayoutResponse{
		Layout:    &doc,
		UpdatedAt: updatedAt.UTC().Format(time.RFC3339),
	})
}

// decodeUILayoutBody reads exactly one JSON document under the body cap.
func decodeUILayoutBody(w http.ResponseWriter, r *http.Request) (uiLayoutDoc, error) {
	var doc uiLayoutDoc
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxUILayoutBytes))
	if err := dec.Decode(&doc); err != nil {
		return doc, err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return doc, errUILayoutTrailingData
	}
	return doc, nil
}

// normalizeUILayout trims, dedupes and bounds every field, returning a
// user-facing error naming the offending field.
func normalizeUILayout(doc uiLayoutDoc) (uiLayoutDoc, error) {
	ids, err := normalizeUILayoutCameraIDs(doc.CameraIDs, "cameraIds")
	if err != nil {
		return uiLayoutDoc{}, err
	}
	doc.CameraIDs = ids

	if err := validateUILayoutGrid(doc.MaxGridCameras, "maxGridCameras"); err != nil {
		return uiLayoutDoc{}, err
	}
	if err := validateUILayoutRotation(doc.RotationSecs, "rotationSecs"); err != nil {
		return uiLayoutDoc{}, err
	}

	doc.WallTemplateID = strings.TrimSpace(doc.WallTemplateID)
	if err := validateUILayoutTemplateID(doc.WallTemplateID, "wallTemplateId"); err != nil {
		return uiLayoutDoc{}, err
	}

	if len(doc.Presets) > maxUILayoutPresets {
		return uiLayoutDoc{}, fmt.Errorf("presets: at most %d allowed", maxUILayoutPresets)
	}
	presets := make([]uiLayoutPreset, 0, len(doc.Presets))
	for i, p := range doc.Presets {
		field := fmt.Sprintf("presets[%d]", i)

		p.ID = strings.TrimSpace(p.ID)
		if utf8.RuneCountInString(p.ID) > maxUILayoutPresetIDLen {
			return uiLayoutDoc{}, fmt.Errorf("%s.id: too long", field)
		}

		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" {
			return uiLayoutDoc{}, fmt.Errorf("%s.name: required", field)
		}
		if utf8.RuneCountInString(p.Name) > maxUILayoutPresetName {
			return uiLayoutDoc{}, fmt.Errorf("%s.name: at most %d characters", field, maxUILayoutPresetName)
		}

		p.CameraIDs, err = normalizeUILayoutCameraIDs(p.CameraIDs, field+".cameraIds")
		if err != nil {
			return uiLayoutDoc{}, err
		}
		if err := validateUILayoutGrid(p.MaxGridCameras, field+".maxGridCameras"); err != nil {
			return uiLayoutDoc{}, err
		}
		if err := validateUILayoutRotation(p.RotationSecs, field+".rotationSecs"); err != nil {
			return uiLayoutDoc{}, err
		}

		p.WallTemplateID = strings.TrimSpace(p.WallTemplateID)
		if err := validateUILayoutTemplateID(p.WallTemplateID, field+".wallTemplateId"); err != nil {
			return uiLayoutDoc{}, err
		}
		if p.SavedAt < 0 {
			return uiLayoutDoc{}, fmt.Errorf("%s.savedAt: must not be negative", field)
		}

		presets = append(presets, p)
	}
	doc.Presets = presets

	return doc, nil
}

func normalizeUILayoutCameraIDs(in []string, field string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, id := range in {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if utf8.RuneCountInString(id) > maxUILayoutCameraIDLen {
			return nil, fmt.Errorf("%s: camera id longer than %d characters", field, maxUILayoutCameraIDLen)
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	if len(out) > maxUILayoutCameras {
		return nil, fmt.Errorf("%s: at most %d cameras allowed", field, maxUILayoutCameras)
	}
	return out, nil
}

func validateUILayoutGrid(n int, field string) error {
	if n < 1 || n > maxUILayoutGridCameras {
		return fmt.Errorf("%s: must be between 1 and %d", field, maxUILayoutGridCameras)
	}
	return nil
}

func validateUILayoutRotation(n int, field string) error {
	if n < 0 || n > maxUILayoutRotationSecs {
		return fmt.Errorf("%s: must be between 0 and %d", field, maxUILayoutRotationSecs)
	}
	return nil
}

func validateUILayoutTemplateID(id, field string) error {
	if id == "" {
		return fmt.Errorf("%s: required", field)
	}
	if utf8.RuneCountInString(id) > maxUILayoutTemplateID {
		return fmt.Errorf("%s: at most %d characters", field, maxUILayoutTemplateID)
	}
	return nil
}
