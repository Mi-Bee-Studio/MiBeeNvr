package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
)

// CameraRow represents a camera record from the SQLite database.
// Shared fields with config.CameraConfig: ID, Name, Protocol, Encoding, URL, Username,
// ONVIFEndpoint, ProfileToken, StreamEncoding.
// CameraRow adds DB-only fields: Description, Location, Brand, Model, SerialNumber,
// RetentionDays, Status, LastSeen, HasPassword, merge config, archive fields.
type CameraRow struct {
	ID            string               `json:"id"`
	Name          string               `json:"name"`
	Protocol      string               `json:"protocol"`
	Encoding      string               `json:"encoding,omitempty"`
	URL           string               `json:"url"`
	Description   string               `json:"description,omitempty"`
	Location      string               `json:"location,omitempty"`
	Brand         string               `json:"brand,omitempty"`
	Model         string               `json:"model,omitempty"`
	SerialNumber  string               `json:"serial_number,omitempty"`
	RetentionDays int                  `json:"retention_days,omitempty"`
	Status        model.RecorderStatus `json:"status"`
	ErrorType     *string              `json:"error_type,omitempty"`
	ErrorDetail   *string              `json:"error_detail,omitempty"`
	LastSeen      *time.Time           `json:"last_seen,omitempty"`
	Username      string               `json:"username,omitempty"`
	HasPassword   bool                 `json:"has_password"`
	// Per-camera merge config (nil = use global)
	MergeEnabled            *bool      `json:"merge_enabled,omitempty"`
	MergeCheckInterval      *string    `json:"merge_check_interval,omitempty"`
	MergeWindowSize         *string    `json:"merge_window_size,omitempty"`
	MergeBatchLimit         *int       `json:"merge_batch_limit,omitempty"`
	MergeMinSegmentAge      *string    `json:"merge_min_segment_age,omitempty"`
	MergeMinSegmentsToMerge *int       `json:"merge_min_segments_to_merge,omitempty"`
	ONVIFEndpoint           string     `json:"onvif_endpoint,omitempty"`
	ProfileToken            string     `json:"profile_token,omitempty"`
	StreamEncoding          string     `json:"stream_encoding,omitempty"`
	Archived                bool       `json:"archived"`
	ArchivedAt              *time.Time `json:"archived_at,omitempty"`
	ArchiveRetentionDays    int        `json:"archive_retention_days,omitempty"`
	// Transcoding config injected from YAML at API response time
	Transcoding *config.CameraTranscodingConfig `json:"transcoding,omitempty"`
	// Channel injected from YAML at API response time (Xiaomi dual-lens)
	Channel string `json:"channel,omitempty"`
	// AudioEnabled injected from YAML at API response time
	AudioEnabled bool `json:"audio_enabled"`
	// AudioInRecordings injected from YAML at API response time — the edit
	// form repopulates from this, so without it the checkbox comes back
	// unchecked and the next save silently clears the stored value.
	AudioInRecordings bool `json:"audio_in_recordings,omitempty"`
	// Push/ingest fields injected from YAML at API response time (SRT/RTMP).
	// Persisted via UpsertCameraIngest (separate from UpsertCamera).
	StreamKey     string `json:"stream_key,omitempty"`
	SRTPassphrase string `json:"srt_passphrase,omitempty"`
	SRTStreamID   string `json:"srt_stream_id,omitempty"`
	// Push-out relay targets + retention, injected from YAML at API response time.
	PushTargets       []config.PushTargetConfig `json:"push_targets,omitempty"`
	VisionTargets     []string                  `json:"vision_targets,omitempty"`
	PushRetentionDays *int                      `json:"push_retention_days,omitempty"`
	// StableID is the ONVIF serial number used for IP self-healing.
	// Persisted in DB via UpsertCamera / UpdateCameraStableID.
	StableID    string   `json:"stable_id,omitempty"`
	SubnetHints []string `json:"subnet_hints,omitempty"`
	// Sub-stream fields (#512), injected from YAML at API response time —
	// the edit form round-trips them so a save can't silently clear an
	// auto-discovered sub_profile_token.
	SubProfileToken string `json:"sub_profile_token,omitempty"`
	SubStreamURL    string `json:"sub_stream_url,omitempty"`
	// Dark frame filtering (injected from YAML at API response time)
	DarkFrameFilterEnabled bool `json:"dark_frame_filter_enabled"`
	DarkFrameThreshold     int  `json:"dark_frame_threshold"`
	// Recording gate (injected from YAML at API response time). nil = record;
	// pointer to false = live-only (no segments written to disk).
	RecordingEnabled *bool `json:"recording_enabled,omitempty"`
	// Recording schedule (injected from YAML at API response time)
	RecordingSchedule *config.ScheduleConfig `json:"recording_schedule,omitempty"`
	// Recording mode (injected from YAML at API response time, #435): ""
	// / "continuous" = normal segments; "adaptive" = dynamic timelapse that
	// drops to sparse keyframes while the compressed-domain activity signal
	// stays calm. Adaptive holds its tuning knobs (nil = recorder defaults).
	RecordingMode string `json:"recording_mode,omitempty"`
	// MotionSource selects the camera's motion signal (#711): ""/"nvr" or
	// "camera:onvif" (Pull-Point MotionAlarm subscription).
	MotionSource string `json:"motion_source,omitempty"`
	// ImagingType labels the device's imaging channel (dual-spectrum support):
	// ""/"visible" = visible light; "thermal" = the thermal channel. Config-
	// injected (not a DB column). Semantic label + default-policy key (AI push
	// skip, motion-gating caveat) — recording itself is identical.
	ImagingType string `json:"imaging_type,omitempty"`
	// SpectrumGroup explicitly links the channels of one dual-spectrum
	// device that register as separate GB28181 SIP devices (distinct
	// gb28181.device_id). Config-injected (not a DB column); shared non-
	// empty values make the entries spectrum siblings in the live view.
	SpectrumGroup string `json:"spectrum_group,omitempty"`
	// AutoTimeSync (#time-sync): nil = follow time_sync.auto; false = never
	// auto-correct this camera. Config-injected (not a DB column).
	AutoTimeSync *bool `json:"auto_time_sync,omitempty"`
	// MJPEGForm selects the MJPEG/JPEG segment shape (#761): ""/"avi"
	// (single-file AVI container, default) or "dir" (legacy per-frame
	// directory). Applies on NVR restart.
	MJPEGForm string `json:"mjpeg_form,omitempty"`
	// RecordingTier marks the dual-stream tier (#637): ""/"single" or "tiered"
	// (continuous sub-stream recording). Read by the tiered-recording service;
	// changes apply on NVR restart.
	RecordingTier string `json:"recording_tier,omitempty"`
	// Pixgate config (#636): classic-CV gate over a sampled sub-stream decode.
	Pixgate  *config.CameraPixgateConfig     `json:"pixgate,omitempty"`
	Adaptive *config.AdaptiveRecordingConfig `json:"adaptive,omitempty"`
	// Audio trigger (#478): loudness input for recording_mode: adaptive.
	AudioTrigger *config.CameraAudioTriggerConfig `json:"audio_trigger,omitempty"`
	// Preset patrol (#1443): config-injected (not a DB column).
	Patrol *config.PatrolConfig `json:"patrol,omitempty"`
	// Cascade gate (injected from YAML at API response time): false = hidden
	// from the GB28181 cascade catalog, INVITEs refused. nil = exposed.
	CascadeEnabled *bool `json:"cascade_enabled,omitempty"`
	// ActivationState: "active" (recorder runs) or "pending_activation"
	// (persisted + visible but recorder not started — awaiting credentials).
	// "" is treated as "active". Set by auto-discover for authenticated devices.
	ActivationState string `json:"activation_state,omitempty"`
	// GB28181 channel binding, injected from YAML at API response time.
	// Without it the camera edit form cannot show the DeviceID/ChannelID a
	// gb28181 camera is bound to (always-empty fields, forced re-entry).
	GB28181 *config.GB28181ChannelConfig `json:"gb28181,omitempty"`
	// GroupName is the camera-management grouping label (v36). UI organization
	// only — the recorder never reads it. '' = ungrouped.
	GroupName string `json:"group,omitempty"`
	// AudioLinkCameraID associates an audio-only source device (encoding
	// "audio") with the video camera its recordings should replay alongside.
	// '' = free-standing mic. DB-backed metadata (v43), never in YAML.
	AudioLinkCameraID string `json:"audio_link_camera_id,omitempty"`
}

func (d *DB) ListCameras(ctx context.Context) ([]CameraRow, error) {
	rows, err := d.readConn().QueryContext(ctx, `SELECT id, name, protocol, encoding, url, description, location, brand, model, serial_number, stable_id, retention_days, username, CASE WHEN password IS NOT NULL AND password != '' THEN 1 ELSE 0 END as has_password,
		merge_enabled, merge_check_interval, merge_window_size, merge_batch_limit, merge_min_segment_age, merge_min_segments_to_merge,
		onvif_endpoint, profile_token, stream_encoding,
		archived, archived_at, archive_retention_days,
		COALESCE(activation_state, 'active'),
		COALESCE(group_name, ''),
		COALESCE(audio_link_camera_id, '')
		FROM cameras WHERE archived=0 ORDER BY id;`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []CameraRow
	for rows.Next() {
		var c CameraRow
		var mergeEnabled sql.NullBool
		var mergeCheckInterval, mergeWindowSize, mergeMinSegmentAge sql.NullString
		var mergeBatchLimit, mergeMinSegmentsToMerge sql.NullInt64
		var archivedAtStr sql.NullString
		if err := rows.Scan(&c.ID, &c.Name, &c.Protocol, &c.Encoding, &c.URL, &c.Description, &c.Location, &c.Brand, &c.Model, &c.SerialNumber, &c.StableID, &c.RetentionDays, &c.Username, &c.HasPassword,
			&mergeEnabled, &mergeCheckInterval, &mergeWindowSize, &mergeBatchLimit, &mergeMinSegmentAge, &mergeMinSegmentsToMerge,
			&c.ONVIFEndpoint, &c.ProfileToken, &c.StreamEncoding,
			&c.Archived, &archivedAtStr, &c.ArchiveRetentionDays,
			&c.ActivationState, &c.GroupName, &c.AudioLinkCameraID); err != nil {
			return nil, err
		}
		c.MergeEnabled = nullBoolToPtr(mergeEnabled)
		c.MergeCheckInterval = nullStringToPtr(mergeCheckInterval)
		c.MergeWindowSize = nullStringToPtr(mergeWindowSize)
		c.MergeBatchLimit = nullInt64ToPtr(mergeBatchLimit)
		c.MergeMinSegmentAge = nullStringToPtr(mergeMinSegmentAge)
		c.MergeMinSegmentsToMerge = nullInt64ToPtr(mergeMinSegmentsToMerge)
		if archivedAtStr.Valid && archivedAtStr.String != "" {
			t := scanTime(archivedAtStr)
			c.ArchivedAt = &t
		}
		res = append(res, c)
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// UnusedCameraCandidate is a camera that was never activated and has no
// recording files. These are auto-discovery residue (or stale virtual devices)
// safe to delete permanently via the manual cleanup endpoint.
type UnusedCameraCandidate struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Protocol        string `json:"protocol"`
	URL             string `json:"url"`
	ActivationState string `json:"activation_state"`
	Archived        bool   `json:"archived"`
}

// ListUnusedCameraCandidates returns cameras that have never been activated
// (pending_activation) AND have zero rows in recordings. Archived cameras are
// included: archiving is a separate reversible flow and must not protect a
// never-activated, recording-less camera from manual permanent cleanup.
// Both conditions are required so an activated camera or any camera with
// recordings (including archived recordings) is never selected.
func (d *DB) ListUnusedCameraCandidates(ctx context.Context) ([]UnusedCameraCandidate, error) {
	rows, err := d.readConn().QueryContext(ctx, `SELECT c.id, c.name, c.protocol, c.url,
		COALESCE(c.activation_state, 'active'), c.archived
		FROM cameras c
		WHERE COALESCE(c.activation_state, 'active')='pending_activation'
		  AND NOT EXISTS (SELECT 1 FROM recordings r WHERE r.camera_id=c.id)
		ORDER BY c.id;`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []UnusedCameraCandidate
	for rows.Next() {
		var c UnusedCameraCandidate
		if err := rows.Scan(&c.ID, &c.Name, &c.Protocol, &c.URL, &c.ActivationState, &c.Archived); err != nil {
			return nil, err
		}
		res = append(res, c)
	}
	return res, rows.Err()
}

// ListArchivedCameras returns only cameras marked as archived.
func (d *DB) ListArchivedCameras(ctx context.Context) ([]CameraRow, error) {
	rows, err := d.readConn().QueryContext(ctx, `SELECT id, name, protocol, encoding, url, description, location, brand, model, serial_number, stable_id, retention_days, username, CASE WHEN password IS NOT NULL AND password != '' THEN 1 ELSE 0 END as has_password,
		merge_enabled, merge_check_interval, merge_window_size, merge_batch_limit, merge_min_segment_age, merge_min_segments_to_merge,
		onvif_endpoint, profile_token, stream_encoding,
		archived, archived_at, archive_retention_days,
		COALESCE(activation_state, 'active'),
		COALESCE(group_name, ''),
		COALESCE(audio_link_camera_id, '')
		FROM cameras WHERE archived=1 ORDER BY id;`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []CameraRow
	for rows.Next() {
		var c CameraRow
		var mergeEnabled sql.NullBool
		var mergeCheckInterval, mergeWindowSize, mergeMinSegmentAge sql.NullString
		var mergeBatchLimit, mergeMinSegmentsToMerge sql.NullInt64
		var archivedAtStr sql.NullString
		if err := rows.Scan(&c.ID, &c.Name, &c.Protocol, &c.Encoding, &c.URL, &c.Description, &c.Location, &c.Brand, &c.Model, &c.SerialNumber, &c.StableID, &c.RetentionDays, &c.Username, &c.HasPassword,
			&mergeEnabled, &mergeCheckInterval, &mergeWindowSize, &mergeBatchLimit, &mergeMinSegmentAge, &mergeMinSegmentsToMerge,
			&c.ONVIFEndpoint, &c.ProfileToken, &c.StreamEncoding,
			&c.Archived, &archivedAtStr, &c.ArchiveRetentionDays,
			&c.ActivationState, &c.GroupName, &c.AudioLinkCameraID); err != nil {
			return nil, err
		}
		c.MergeEnabled = nullBoolToPtr(mergeEnabled)
		c.MergeCheckInterval = nullStringToPtr(mergeCheckInterval)
		c.MergeWindowSize = nullStringToPtr(mergeWindowSize)
		c.MergeBatchLimit = nullInt64ToPtr(mergeBatchLimit)
		c.MergeMinSegmentAge = nullStringToPtr(mergeMinSegmentAge)
		c.MergeMinSegmentsToMerge = nullInt64ToPtr(mergeMinSegmentsToMerge)
		if archivedAtStr.Valid && archivedAtStr.String != "" {
			t := scanTime(archivedAtStr)
			c.ArchivedAt = &t
		}
		res = append(res, c)
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// UpsertCamera inserts or updates a camera record in the database.
//
// The onvifEndpoint is normalized to its canonical form (default port :80/:443
// elided, scheme/host lowercased) before storage so that dedup queries can use
// a normalized comparison and a device discovered as "http://1.2.3.4/..." still
// matches a later write of "http://1.2.3.4:80/..." (#175).
//
// A conflicting update deliberately does NOT touch the archived flag: the boot
// sync (camera lifecycle) re-upserts every YAML entry, and a partially-failed
// archive that left the config entry behind must stay archived instead of
// being resurrected (see TestCascadeSource_ExcludesArchivedCameras). Deliberate
// re-enrollment resurrects via AddCamera → UnarchiveCamera instead.
func (d *DB) UpsertCamera(ctx context.Context, id, name, protocol, encoding, url, username, password string, onvifEndpoint, profileToken, streamEncoding, stableID string) error {
	q := `INSERT INTO cameras(id, name, protocol, encoding, url, username, password, onvif_endpoint, profile_token, stream_encoding, stable_id) VALUES(?,?,?,?,?,?,?,?,?,?,?)

		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, protocol=excluded.protocol, encoding=excluded.encoding, url=excluded.url, username=excluded.username, password=excluded.password, onvif_endpoint=excluded.onvif_endpoint, profile_token=excluded.profile_token, stream_encoding=excluded.stream_encoding, stable_id=excluded.stable_id;`

	_, err := d.db.ExecContext(ctx, q, id, name, protocol, encoding, url, username, password, NormalizeOnvifEndpoint(onvifEndpoint), profileToken, streamEncoding, stableID)

	return err
}

// UpsertCameraIngest writes the push/ingest columns (stream_key, srt_passphrase,
// srt_stream_id) for a camera. Kept separate from UpsertCamera (which ~60 call
// sites use) to avoid a sweeping signature change — mirrors the
// UpsertCameraMerge pattern. Only relevant for srt/rtmp protocol cameras.
func (d *DB) UpsertCameraIngest(ctx context.Context, cameraID, streamKey, srtPassphrase, srtStreamID string) error {
	q := `UPDATE cameras SET stream_key=?, srt_passphrase=?, srt_stream_id=? WHERE id=?;`
	_, err := d.db.ExecContext(ctx, q, streamKey, srtPassphrase, srtStreamID, cameraID)
	return err
}

// UpdateCameraActivationState sets the activation_state column for a camera.
// Empty state is normalized to "active". Used by auto-discover (pending->active
// on credential activation) and by the AddCamera path to persist the state.
func (d *DB) UpdateCameraActivationState(ctx context.Context, cameraID, state string) error {
	if state == "" {
		state = "active"
	}
	_, err := d.db.ExecContext(ctx, `UPDATE cameras SET activation_state=? WHERE id=?;`, state, cameraID)
	return err
}

// CameraExistsByOnvifEndpoint reports whether ANY camera row — including
// ARCHIVED ones — already references the given onvif_endpoint or serial_number.
// Used by auto-discover dedup: ListCameras (the usual dedup source) only
// returns archived=0 rows, so without this an archived camera would be
// invisible to dedup and auto-discover would immediately re-enroll the same
// physical device the user just archived. Querying the whole table (no archived
// filter) closes that gap.
//
// serial is matched against serial_number + stable_id (stable_id is now
// DB-persisted via the v27 migration).
func (d *DB) CameraExistsByOnvifEndpoint(ctx context.Context, onvifEndpoint, serial string) (bool, error) {
	if onvifEndpoint == "" && serial == "" {
		return false, nil
	}
	if onvifEndpoint != "" {
		found, err := d.endpointExists(ctx, onvifEndpoint)
		if err != nil {
			return false, err
		}
		if found {
			return true, nil
		}
	}
	if serial != "" {
		var c int
		if err := d.readConn().QueryRowContext(ctx, `SELECT COUNT(*) FROM cameras WHERE serial_number=? OR stable_id=? LIMIT 1`, serial, serial).Scan(&c); err != nil {
			return false, err
		}
		if c > 0 {
			return true, nil
		}
	}
	return false, nil
}

func (d *DB) GetCamera(ctx context.Context, cameraID string) (*CameraRow, error) {
	var c CameraRow
	var mergeEnabled sql.NullBool
	var mergeCheckInterval, mergeWindowSize, mergeMinSegmentAge sql.NullString
	var mergeBatchLimit, mergeMinSegmentsToMerge sql.NullInt64
	var archivedAtStr sql.NullString
	err := d.readConn().QueryRowContext(ctx, `SELECT id, name, protocol, encoding, url, description, location, brand, model, serial_number, stable_id, retention_days, username, CASE WHEN password IS NOT NULL AND password != '' THEN 1 ELSE 0 END as has_password,
		merge_enabled, merge_check_interval, merge_window_size, merge_batch_limit, merge_min_segment_age, merge_min_segments_to_merge,
		onvif_endpoint, profile_token, stream_encoding,
		archived, archived_at, archive_retention_days,
		COALESCE(activation_state, 'active'),
		COALESCE(group_name, ''),
		COALESCE(audio_link_camera_id, '')
		FROM cameras WHERE id = ?`, cameraID).Scan(
		&c.ID, &c.Name, &c.Protocol, &c.Encoding, &c.URL, &c.Description, &c.Location, &c.Brand, &c.Model, &c.SerialNumber, &c.StableID, &c.RetentionDays, &c.Username, &c.HasPassword,
		&mergeEnabled, &mergeCheckInterval, &mergeWindowSize, &mergeBatchLimit, &mergeMinSegmentAge, &mergeMinSegmentsToMerge,
		&c.ONVIFEndpoint, &c.ProfileToken, &c.StreamEncoding,
		&c.Archived, &archivedAtStr, &c.ArchiveRetentionDays,
		&c.ActivationState, &c.GroupName, &c.AudioLinkCameraID,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	c.MergeEnabled = nullBoolToPtr(mergeEnabled)
	c.MergeCheckInterval = nullStringToPtr(mergeCheckInterval)
	c.MergeWindowSize = nullStringToPtr(mergeWindowSize)
	c.MergeBatchLimit = nullInt64ToPtr(mergeBatchLimit)
	c.MergeMinSegmentAge = nullStringToPtr(mergeMinSegmentAge)
	c.MergeMinSegmentsToMerge = nullInt64ToPtr(mergeMinSegmentsToMerge)
	if archivedAtStr.Valid && archivedAtStr.String != "" {
		t := scanTime(archivedAtStr)
		c.ArchivedAt = &t
	}
	return &c, nil
}

// GetCameraByID retrieves a single camera record by its ID.
// Returns nil if the camera does not exist.
func (d *DB) GetCameraByID(ctx context.Context, cameraID string) (*CameraRow, error) {
	return d.GetCamera(ctx, cameraID)
}

// DeleteCamera removes a camera record from the database.
// Returns an error if the camera does not exist.
func (d *DB) DeleteCamera(ctx context.Context, cameraID string) error {
	res, err := d.db.ExecContext(ctx, `DELETE FROM cameras WHERE id = ?;`, cameraID)
	if err != nil {
		return err
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// DeleteCameraRow removes a camera record from the database.
// Unlike DeleteCamera, this does NOT return an error if the camera does not exist.
func (d *DB) DeleteCameraRow(ctx context.Context, cameraID string) error {
	_, err := d.db.ExecContext(ctx, `DELETE FROM cameras WHERE id = ?;`, cameraID)
	return err
}

// UpdateCameraMetadata updates DB-only metadata fields for a camera.
func (d *DB) UpdateCameraMetadata(ctx context.Context, id, description, location, brand, model, serialNumber string, retentionDays int) error {
	q := `UPDATE cameras SET description=?, location=?, brand=?, model=?, serial_number=?, retention_days=? WHERE id=?;`
	_, err := d.db.ExecContext(ctx, q, description, location, brand, model, serialNumber, retentionDays, id)
	return err
}

// UpdateCameraGroup sets the camera-management group label (v36). Empty string
// removes the camera from its group (= ungrouped). Idempotent: does nothing if
// the camera does not exist (0 rows affected).
func (d *DB) UpdateCameraGroup(ctx context.Context, id, group string) error {
	_, err := d.db.ExecContext(ctx, `UPDATE cameras SET group_name=? WHERE id=?;`, group, id)
	return err
}

// UpdateCameraAudioLink sets the audio-device → video-camera association (v43).
// Empty string clears the link (= free-standing mic). Idempotent: does nothing
// if the camera does not exist (0 rows affected). Existence/cycle validation of
// the target is the caller's (API layer) job — the DB layer stays dumb.
func (d *DB) UpdateCameraAudioLink(ctx context.Context, id, targetCameraID string) error {
	_, err := d.db.ExecContext(ctx, `UPDATE cameras SET audio_link_camera_id=? WHERE id=?;`, targetCameraID, id)
	return err
}

// UpdateCameraStableID updates the stable_id column for a camera.
// stable_id is the ONVIF serial number used for IP self-healing.
// Idempotent: does nothing if cameraID does not exist (0 rows affected).
func (d *DB) UpdateCameraStableID(ctx context.Context, cameraID, stableID string) error {
	_, err := d.db.ExecContext(ctx, `UPDATE cameras SET stable_id=? WHERE id=?;`, stableID, cameraID)
	return err
}

// GetCameraStableID retrieves the stable_id for a camera.
// Returns empty string if camera not found or stable_id is not set.
func (d *DB) GetCameraStableID(ctx context.Context, cameraID string) (string, error) {
	var stableID string
	err := d.readConn().QueryRowContext(ctx, `SELECT COALESCE(stable_id, '') FROM cameras WHERE id=? LIMIT 1`, cameraID).Scan(&stableID)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", err
	}
	return stableID, nil
}

// UpdateCameraEncoding updates the encoding column for a camera.
//
// encoding is the resolved video codec (lowercase: "h264"/"h265"/"mjpeg"/"jpeg")
// persisted at runtime after the recorder probes the real stream. This is the
// single-column runtime backfill that complements UpsertCamera (which overwrites
// the whole row and would otherwise clobber a just-resolved value when an
// unrelated field is updated). Mirrors UpdateCameraStableID. Idempotent: does
// nothing if cameraID does not exist (0 rows affected). See issue #112.
func (d *DB) UpdateCameraEncoding(ctx context.Context, cameraID, encoding string) error {
	_, err := d.db.ExecContext(ctx, `UPDATE cameras SET encoding=? WHERE id=?;`, encoding, cameraID)
	return err
}

// UpdateCameraStreamEncoding updates the stream_encoding column for a camera.
//
// stream_encoding is the ONVIF-specific uppercase codec ("H264"/"H265") used by
// the ONVIF recorder's claimedEncoding/detectEncoding path. Persisted alongside
// encoding so both fields stay consistent across recorder restarts. Mirrors
// UpdateCameraEncoding. See issue #112.
func (d *DB) UpdateCameraStreamEncoding(ctx context.Context, cameraID, streamEncoding string) error {
	_, err := d.db.ExecContext(ctx, `UPDATE cameras SET stream_encoding=? WHERE id=?;`, streamEncoding, cameraID)
	return err
}

// GetCameraEncoding retrieves the encoding for a camera.
// Returns empty string if camera not found or encoding is not set.
// Used by the startup backfill (YAML→DB) and by ensureEncoding to decide
// whether a runtime probe is needed.
func (d *DB) GetCameraEncoding(ctx context.Context, cameraID string) (string, error) {
	var encoding string
	err := d.readConn().QueryRowContext(ctx, `SELECT COALESCE(encoding, '') FROM cameras WHERE id=? LIMIT 1`, cameraID).Scan(&encoding)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", err
	}
	return encoding, nil
}

// CameraExistsByStableID reports whether any camera row (including archived)
// has the given stable_id. Used for dedup when enrolling a device by its
// ONVIF serial number.
func (d *DB) CameraExistsByStableID(ctx context.Context, stableID string) (bool, error) {
	if stableID == "" {
		return false, nil
	}
	var c int
	if err := d.readConn().QueryRowContext(ctx, `SELECT COUNT(*) FROM cameras WHERE stable_id=? LIMIT 1`, stableID).Scan(&c); err != nil {
		return false, err
	}
	return c > 0, nil
}

// CameraIDByStableID returns the camera_id of any row (including ARCHIVED ones)
// whose stable_id matches. Used by auto-discover to recognize that a discovered
// device is a known physical camera (so its endpoint can be UPDATED rather than
// re-enrolling a duplicate row) — the IP-change / DHCP-roaming scenario.
//
// Mirrors CameraExistsByStableID but returns the id instead of a bool, so the
// caller can target the existing row with UpdateCamera. Returns ("", nil) when
// stableID is empty or no row matches (sql.ErrNoRows is treated as "not found",
// NOT an error, matching GetCameraStableID's convention).
func (d *DB) CameraIDByStableID(ctx context.Context, stableID string) (string, error) {
	if stableID == "" {
		return "", nil
	}
	var id string
	err := d.readConn().QueryRowContext(ctx, `SELECT id FROM cameras WHERE stable_id=? LIMIT 1`, stableID).Scan(&id)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", err
	}
	return id, nil
}

// GetCameraOnvifEndpoint returns the onvif_endpoint of a camera by ID. Used by
// auto-discover's roaming check to compare the discovered endpoint against the
// existing one without loading the full CameraRow. Returns ("", nil) when the
// camera does not exist (sql.ErrNoRows treated as "not found", not an error),
// mirroring GetCameraStableID's convention.
func (d *DB) GetCameraOnvifEndpoint(ctx context.Context, cameraID string) (string, error) {
	var ep string
	err := d.readConn().QueryRowContext(ctx, `SELECT COALESCE(onvif_endpoint, '') FROM cameras WHERE id=? LIMIT 1`, cameraID).Scan(&ep)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", err
	}
	return ep, nil
}

// CameraIDByOnvifEndpoint returns the camera_id and matchKind of any row
// (including ARCHIVED ones) that matches the given onvif_endpoint or serial.
// matchKind is "endpoint" when the onvif_endpoint column matched, "serial" when
// the serial_number OR stable_id column matched the serial argument, and "" when
// nothing matched.
//
// Used by auto-discover: an "endpoint" match means the SAME device at the SAME
// address is already enrolled (skip — nothing to do); a "serial" match means the
// SAME physical device reappeared at a NEW address (UPDATE the endpoint instead
// of creating a duplicate). Mirrors CameraExistsByOnvifEndpoint's query shape
// but returns id + matchKind so the caller can branch on the match type.
func (d *DB) CameraIDByOnvifEndpoint(ctx context.Context, onvifEndpoint, serial string) (cameraID, matchKind string, err error) {
	if onvifEndpoint == "" && serial == "" {
		return "", "", nil
	}
	if onvifEndpoint != "" {
		id, found, err := d.cameraIDByEndpoint(ctx, onvifEndpoint)
		if err != nil {
			return "", "", err
		}
		if found {
			return id, "endpoint", nil
		}
	}
	if serial != "" {
		var id string
		// Check both serial_number and stable_id (mirrors CameraExistsByOnvifEndpoint).
		if err := d.readConn().QueryRowContext(ctx, `SELECT id FROM cameras WHERE serial_number=? OR stable_id=? LIMIT 1`, serial, serial).Scan(&id); err != nil {
			if err != sql.ErrNoRows {
				return "", "", err
			}
		} else {
			return id, "serial", nil
		}
	}
	return "", "", nil
}

// ReassignCameraStableID moves a stable_id from one camera to another.
// Previously used to atomically transfer the identity when merging duplicate
// camera records. Sets the old camera's stable_id to empty string.
func (d *DB) ReassignCameraStableID(ctx context.Context, fromCameraID, toCameraID string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("reassign stable_id begin tx: %w", err)
	}
	defer tx.Rollback() // no-op if committed

	var stableID string
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(stable_id, '') FROM cameras WHERE id=? LIMIT 1`, fromCameraID).Scan(&stableID); err != nil {
		if err == sql.ErrNoRows {
			return nil // source camera gone, nothing to reassign
		}
		return fmt.Errorf("reassign stable_id read source: %w", err)
	}
	if stableID == "" {
		return nil // nothing to reassign
	}

	if _, err := tx.ExecContext(ctx, `UPDATE cameras SET stable_id='' WHERE id=?`, fromCameraID); err != nil {
		return fmt.Errorf("reassign stable_id clear source: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `UPDATE cameras SET stable_id=? WHERE id=?`, stableID, toCameraID); err != nil {
		return fmt.Errorf("reassign stable_id set dest: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("reassign stable_id commit: %w", err)
	}
	return nil
}

// ReassignCameraData atomically re-tags all related data rows from sourceCameraID
// to targetCameraID in a single transaction. Updates recordings, camera_health_events,
// ai_events, and transcoding_tasks tables.
// Returns an error if the target camera does not exist.
// Does NOT delete the source camera row — call DeleteCameraRow separately.
func (d *DB) ReassignCameraData(ctx context.Context, sourceCameraID, targetCameraID string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("reassign data begin tx: %w", err)
	}
	defer tx.Rollback() // no-op if committed

	// Pre-check: target camera must exist
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM cameras WHERE id=? LIMIT 1`, targetCameraID).Scan(&exists); err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("target camera %q not found", targetCameraID)
		}
		return fmt.Errorf("reassign data check target: %w", err)
	}

	// Re-tag recordings — also rewrite path columns (file_path, merge_path)
	// so they point to the target camera's directory instead of the source camera's.
	// Without this, the disk step (which moves files to target dir) would leave the DB
	// pointing to the now-empty source dir, breaking playback and orphaning every row.
	if _, err := tx.ExecContext(ctx,
		`UPDATE recordings SET camera_id=? WHERE camera_id=?`, targetCameraID, sourceCameraID); err != nil {
		return fmt.Errorf("reassign recordings: %w", err)
	}

	// Rewrite path columns: file_path may be NULL or empty; only rewrite when it contains sourceID.
	// Use REPLACE() to swap the source camera ID prefix in the directory and filename components.
	if _, err := tx.ExecContext(ctx,
		`UPDATE recordings SET file_path = REPLACE(file_path, ?, ?) WHERE camera_id=? AND file_path LIKE ?`,
		sourceCameraID, targetCameraID, targetCameraID, "%"+sourceCameraID+"%"); err != nil {
		return fmt.Errorf("rewrite file_path: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE recordings SET merge_path = REPLACE(merge_path, ?, ?) WHERE camera_id=? AND merge_path LIKE ?`,
		sourceCameraID, targetCameraID, targetCameraID, "%"+sourceCameraID+"%"); err != nil {
		return fmt.Errorf("rewrite merge_path: %w", err)
	}
	// Re-tag camera_health_events
	if _, err := tx.ExecContext(ctx, `UPDATE camera_health_events SET camera_id=? WHERE camera_id=?`, targetCameraID, sourceCameraID); err != nil {
		return fmt.Errorf("reassign health events: %w", err)
	}

	// Re-tag ai_events
	if _, err := tx.ExecContext(ctx, `UPDATE ai_events SET camera_id=? WHERE camera_id=?`, targetCameraID, sourceCameraID); err != nil {
		return fmt.Errorf("reassign ai events: %w", err)
	}

	// Re-tag transcoding_tasks
	if _, err := tx.ExecContext(ctx, `UPDATE transcoding_tasks SET camera_id=? WHERE camera_id=?`, targetCameraID, sourceCameraID); err != nil {
		return fmt.Errorf("reassign transcoding tasks: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("reassign data commit: %w", err)
	}
	return nil
}

// ── Camera group registry (v37) ─────────────────────────────────────────────
//
// The registry exists so an EMPTY group can survive with no member camera
// (created on the management page ahead of dragging cameras in). The
// per-camera group_name column remains the membership source of truth —
// ListCameraGroups returns only registered names, callers union it with the
// names derived from cameras.

// ListCameraGroups returns the registered group names in user-defined order
// (position; ties fall back to creation order then name).
func (d *DB) ListCameraGroups(ctx context.Context) ([]string, error) {
	rows, err := d.readConn().QueryContext(ctx,
		`SELECT name FROM camera_groups ORDER BY position, created_at, name;`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		res = append(res, name)
	}
	return res, rows.Err()
}

// UpsertCameraGroup registers a group name, appended AFTER the last existing
// group (a fresh group belongs at the end, not interleaved). Idempotent:
// re-registering an existing name keeps its position.
func (d *DB) UpsertCameraGroup(ctx context.Context, name string) error {
	_, err := d.db.ExecContext(ctx, `INSERT OR IGNORE INTO camera_groups(name, position)
		VALUES(?, COALESCE((SELECT MAX(position) FROM camera_groups), -1) + 1);`, name)
	return err
}

// SetCameraGroupsOrder stores the full named-group order (v38 drag-to-reorder):
// each listed name gets position=index; unknown names are registered (a
// derived-only group being reordered becomes persistent). Groups absent from
// the list keep their old positions.
func (d *DB) SetCameraGroupsOrder(ctx context.Context, names []string) error {
	_, err := d.withConn(ctx, func(conn *sql.Conn) (int64, error) {
		for i, name := range names {
			if _, err := conn.ExecContext(ctx, `INSERT INTO camera_groups(name, position) VALUES(?, ?)
				ON CONFLICT(name) DO UPDATE SET position=excluded.position;`, name, i); err != nil {
				return 0, fmt.Errorf("set position of group %q: %w", name, err)
			}
		}
		return 0, nil
	})
	return err
}

// RenameCameraGroup renames a group everywhere in one transaction: the
// registry row (if any) and every member camera's group_name. Renaming onto
// an existing name merges the two groups (both member sets land on the target
// name; the source registry row is dropped). Works for derived-only groups
// (cameras carry the label but no registry row exists — the target name gets
// registered).
func (d *DB) RenameCameraGroup(ctx context.Context, oldName, newName string) error {
	if oldName == "" || newName == "" || oldName == newName {
		return fmt.Errorf("rename requires non-empty, distinct group names")
	}
	_, err := d.withConn(ctx, func(conn *sql.Conn) (int64, error) {
		if _, err := conn.ExecContext(ctx,
			`UPDATE cameras SET group_name=? WHERE group_name=?;`, newName, oldName); err != nil {
			return 0, fmt.Errorf("move member cameras: %w", err)
		}
		// Register the target WITHOUT clobbering an existing row (merge keeps
		// the target's slot); a fresh row inherits the source's position, or
		// appends after the last group when the source wasn't registered.
		if _, err := conn.ExecContext(ctx, `INSERT INTO camera_groups(name, position)
			VALUES(?,
				COALESCE((SELECT position FROM camera_groups WHERE name=?),
				         COALESCE((SELECT MAX(position) FROM camera_groups), -1) + 1))
			ON CONFLICT(name) DO NOTHING;`, newName, oldName); err != nil {
			return 0, fmt.Errorf("register target group: %w", err)
		}
		if _, err := conn.ExecContext(ctx,
			`DELETE FROM camera_groups WHERE name=?;`, oldName); err != nil {
			return 0, fmt.Errorf("drop source group row: %w", err)
		}
		return 0, nil
	})
	return err
}

// DeleteCameraGroup removes the registry row and ungroups every member
// camera (their group_name is cleared to ”; the cameras themselves are
// untouched). Works for derived-only groups too (registry miss is not an
// error). Returns the number of cameras ungrouped.
func (d *DB) DeleteCameraGroup(ctx context.Context, name string) (int64, error) {
	if name == "" {
		return 0, fmt.Errorf("group name cannot be empty")
	}
	ungrouped, err := d.withConn(ctx, func(conn *sql.Conn) (int64, error) {
		res, err := conn.ExecContext(ctx,
			`UPDATE cameras SET group_name='' WHERE group_name=?;`, name)
		if err != nil {
			return 0, fmt.Errorf("ungroup member cameras: %w", err)
		}
		n, _ := res.RowsAffected()
		if _, err := conn.ExecContext(ctx,
			`DELETE FROM camera_groups WHERE name=?;`, name); err != nil {
			return 0, fmt.Errorf("drop group row: %w", err)
		}
		return n, nil
	})
	return ungrouped, err
}

// BatchGetCameraNames returns a map of camera ID to display name for a batch
// of IDs, in a single query (#1167). Unknown IDs are simply absent from the
// result. Archived cameras are included: their recordings stay listed in the
// archive view, which still needs the name.
func (d *DB) BatchGetCameraNames(ctx context.Context, ids []string) (map[string]string, error) {
	if len(ids) == 0 {
		return map[string]string{}, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	q := "SELECT id, name FROM cameras WHERE id IN (" + strings.Join(placeholders, ",") + ")"
	rows, err := d.readConn().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("batch get camera names: %w", err)
	}
	defer rows.Close()
	result := make(map[string]string, len(ids))
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("batch get camera names: %w", err)
		}
		result[id] = name
	}
	return result, rows.Err()
}
