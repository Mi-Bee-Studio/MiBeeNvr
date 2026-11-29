package systemapi

// handlers_ui_layout_test.go — contract of GET/PUT /api/ui/layout (#1207):
// one global surveillance-wall document persisted in the NVR's SQLite
// ui_state table. Last write wins; GET on an unwritten key is a normal empty
// state; the handler normalizes and bounds every field so a hand-edited or
// future-client payload can never poison the shared layout.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
)

func newUILayoutTestServer(t *testing.T) (*server, *storage.DB) {
	t.Helper()

	db, err := storage.New(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	require.NoError(t, db.Init(context.Background()))
	t.Cleanup(func() { _ = db.Close() })

	return &server{deps: Deps{DB: db}}, db
}

func getUILayout(t *testing.T, s *server) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleGetUILayout(rec, httptest.NewRequest(http.MethodGet, "/api/ui/layout", nil))
	return rec
}

func putUILayout(t *testing.T, s *server, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/ui/layout", strings.NewReader(body))
	s.handlePutUILayout(rec, req)
	return rec
}

type uiLayoutTestResponse struct {
	Layout    *uiLayoutDoc `json:"layout"`
	UpdatedAt string       `json:"updated_at"`
}

func decodeUILayout(t *testing.T, rec *httptest.ResponseRecorder) uiLayoutTestResponse {
	t.Helper()
	var resp uiLayoutTestResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return resp
}

func TestUILayout_GetUnsavedIsEmpty(t *testing.T) {
	s, _ := newUILayoutTestServer(t)

	rec := getUILayout(t, s)
	require.Equal(t, http.StatusOK, rec.Code)
	resp := decodeUILayout(t, rec)
	require.Nil(t, resp.Layout)
	require.Empty(t, resp.UpdatedAt)
}

func TestUILayout_PutThenGet(t *testing.T) {
	s, _ := newUILayoutTestServer(t)

	body := `{
		"cameraIds": ["cam-1", "cam-2"],
		"maxGridCameras": 6,
		"photoWall": true,
		"rotationSecs": 30,
		"wallTemplateId": "dual",
		"presets": [{
			"id": "preset-1",
			"name": "前门",
			"cameraIds": ["cam-1"],
			"maxGridCameras": 4,
			"photoWall": false,
			"rotationSecs": 0,
			"wallTemplateId": "hero",
			"savedAt": 1760000000000
		}]
	}`
	rec := putUILayout(t, s, body)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	saved := decodeUILayout(t, rec)
	require.NotNil(t, saved.Layout)
	require.NotEmpty(t, saved.UpdatedAt)
	require.Equal(t, []string{"cam-1", "cam-2"}, saved.Layout.CameraIDs)
	require.Equal(t, 6, saved.Layout.MaxGridCameras)
	require.True(t, saved.Layout.PhotoWall)
	require.Equal(t, 30, saved.Layout.RotationSecs)
	require.Equal(t, "dual", saved.Layout.WallTemplateID)
	require.Len(t, saved.Layout.Presets, 1)
	require.Equal(t, "前门", saved.Layout.Presets[0].Name)
	require.Equal(t, int64(1760000000000), saved.Layout.Presets[0].SavedAt)

	got := decodeUILayout(t, getUILayout(t, s))
	require.NotNil(t, got.Layout)
	require.Equal(t, saved.UpdatedAt, got.UpdatedAt)
	require.Equal(t, saved.Layout, got.Layout)
}

func TestUILayout_NormalizesCameraIDs(t *testing.T) {
	s, _ := newUILayoutTestServer(t)

	rec := putUILayout(t, s, `{
		"cameraIds": [" cam-1 ", "cam-1", "", "   ", "cam-2"],
		"maxGridCameras": 4,
		"rotationSecs": 0,
		"wallTemplateId": "hero"
	}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	resp := decodeUILayout(t, rec)
	require.Equal(t, []string{"cam-1", "cam-2"}, resp.Layout.CameraIDs, "trim, drop blanks, dedupe keeping order")
	require.Empty(t, resp.Layout.Presets)
}

func TestUILayout_RejectsInvalidDocuments(t *testing.T) {
	// Distinct ids so the duplicate-collapse path cannot mask the cap.
	var distinctIDs strings.Builder
	distinctIDs.WriteString(`"cameraIds": [`)
	for i := range 65 {
		if i > 0 {
			distinctIDs.WriteString(",")
		}
		fmt.Fprintf(&distinctIDs, `"cam-%d"`, i)
	}
	distinctIDs.WriteString(`]`)
	tooManyDistinctIDs := distinctIDs.String()
	tooManyPresets := `"presets": [` + strings.TrimSuffix(strings.Repeat(
		`{"name":"p","cameraIds":[],"maxGridCameras":4,"rotationSecs":0,"wallTemplateId":"hero"},`, 4), ",") + `]`

	cases := []struct {
		name string
		body string
	}{
		{"malformed json", `{"cameraIds":`},
		{"unknown trailing data", `{"cameraIds":[]} {"x":1}`},
		{"maxGridCameras zero", `{"cameraIds":[],"maxGridCameras":0,"wallTemplateId":"hero"}`},
		{"maxGridCameras too high", `{"cameraIds":[],"maxGridCameras":65,"wallTemplateId":"hero"}`},
		{"rotationSecs negative", `{"cameraIds":[],"maxGridCameras":4,"rotationSecs":-1,"wallTemplateId":"hero"}`},
		{"rotationSecs too high", `{"cameraIds":[],"maxGridCameras":4,"rotationSecs":86401,"wallTemplateId":"hero"}`},
		{"camera id too long", `{"cameraIds":["` + strings.Repeat("a", 129) + `"],"maxGridCameras":4,"wallTemplateId":"hero"}`},
		{"too many camera ids", `{` + tooManyDistinctIDs + `,"maxGridCameras":4,"wallTemplateId":"hero"}`},
		{"missing wall template", `{"cameraIds":[],"maxGridCameras":4}`},
		{"too many presets", `{"cameraIds":[],"maxGridCameras":4,"wallTemplateId":"hero",` + tooManyPresets + `}`},
		{"preset without name", `{"cameraIds":[],"maxGridCameras":4,"wallTemplateId":"hero","presets":[{"name":"  ","cameraIds":[],"maxGridCameras":4,"rotationSecs":0,"wallTemplateId":"hero"}]}`},
		{"preset name too long", `{"cameraIds":[],"maxGridCameras":4,"wallTemplateId":"hero","presets":[{"name":"` + strings.Repeat("名", 33) + `","cameraIds":[],"maxGridCameras":4,"rotationSecs":0,"wallTemplateId":"hero"}]}`},
		{"preset bad grid", `{"cameraIds":[],"maxGridCameras":4,"wallTemplateId":"hero","presets":[{"name":"p","cameraIds":[],"maxGridCameras":0,"rotationSecs":0,"wallTemplateId":"hero"}]}`},
		{"preset negative savedAt", `{"cameraIds":[],"maxGridCameras":4,"wallTemplateId":"hero","presets":[{"name":"p","cameraIds":[],"maxGridCameras":4,"rotationSecs":0,"wallTemplateId":"hero","savedAt":-5}]}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newUILayoutTestServer(t)
			rec := putUILayout(t, s, tc.body)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

			// Nothing persisted on rejection.
			_, _, found, err := db.GetUIState(context.Background(), uiLayoutKey)
			require.NoError(t, err)
			require.False(t, found)
		})
	}
}

func TestUILayout_RejectsOversizedBody(t *testing.T) {
	s, _ := newUILayoutTestServer(t)

	body := `{"cameraIds":["` + strings.Repeat("a", maxUILayoutBytes) + `"],"maxGridCameras":4,"wallTemplateId":"hero"}`
	rec := putUILayout(t, s, body)
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
}

func TestUILayout_LastWriteWins(t *testing.T) {
	s, _ := newUILayoutTestServer(t)

	require.Equal(t, http.StatusOK, putUILayout(t, s, `{"cameraIds":["cam-1"],"maxGridCameras":4,"wallTemplateId":"hero"}`).Code)
	require.Equal(t, http.StatusOK, putUILayout(t, s, `{"cameraIds":["cam-2"],"maxGridCameras":9,"wallTemplateId":"triple"}`).Code)

	got := decodeUILayout(t, getUILayout(t, s))
	require.NotNil(t, got.Layout)
	require.Equal(t, []string{"cam-2"}, got.Layout.CameraIDs)
	require.Equal(t, 9, got.Layout.MaxGridCameras)
	require.Equal(t, "triple", got.Layout.WallTemplateID)
}

func TestUILayout_CorruptStoredDocumentIsIgnored(t *testing.T) {
	s, db := newUILayoutTestServer(t)

	_, err := db.SetUIState(context.Background(), uiLayoutKey, `{not json`)
	require.NoError(t, err)

	rec := getUILayout(t, s)
	require.Equal(t, http.StatusOK, rec.Code)
	resp := decodeUILayout(t, rec)
	require.Nil(t, resp.Layout)
	require.Empty(t, resp.UpdatedAt)
}
