package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestCameraPushTarget_TranscodeEngineRoundTrip(t *testing.T) {
	t.Parallel()
	h, _, _ := newTestCamHandler(t)

	body := strings.NewReader(`{"name":"NativeRelay","protocol":"rtsp","encoding":"h264","url":"rtsp://cam/stream","push_targets":[{"id":"tgt-1","protocol":"rtmp","url":"rtmp://example.com/live/key","enabled":true,"platform":"generic","transcode_policy":"auto","transcode_engine":"native"}]}`)
	rr := doRequest(t, h.Routes(), "POST", "/api/cameras", body, "", "")
	if rr.Code != http.StatusCreated {
		t.Fatalf("create: expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	var created map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	id, _ := created["id"].(string)
	if id == "" {
		t.Fatalf("missing camera id in %#v", created)
	}
	assertEngine := func(stage string, resp map[string]any) {
		t.Helper()
		pts, ok := resp["push_targets"].([]any)
		if !ok || len(pts) != 1 {
			t.Fatalf("%s: expected 1 push target, got %#v", stage, resp["push_targets"])
		}
		pt, _ := pts[0].(map[string]any)
		if pt["transcode_engine"] != "native" {
			t.Fatalf("%s: transcode_engine = %#v, want native", stage, pt["transcode_engine"])
		}
	}
	assertEngine("POST", created)

	rr = doRequest(t, h.Routes(), "GET", "/api/cameras/"+id, nil, "", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("GET: %d: %s", rr.Code, rr.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode get: %v", err)
	}
	assertEngine("GET", got)

	// Changing the engine via PUT must be echoed back and persisted.
	putBody := strings.NewReader(`{"push_targets":[{"id":"tgt-1","protocol":"rtmp","url":"rtmp://example.com/live/key","enabled":true,"platform":"generic","transcode_policy":"auto","transcode_engine":"auto"}]}`)
	rr = doRequest(t, h.Routes(), "PUT", "/api/cameras/"+id, putBody, "", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT: %d: %s", rr.Code, rr.Body.String())
	}
	var updated map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode put: %v", err)
	}
	pts, _ := updated["push_targets"].([]any)
	if len(pts) != 1 || pts[0].(map[string]any)["transcode_engine"] != "auto" {
		t.Fatalf("PUT response transcode_engine = %#v", updated["push_targets"])
	}
}
