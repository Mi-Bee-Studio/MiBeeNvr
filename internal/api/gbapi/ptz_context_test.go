package gbapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A browser aborting the previous fetch must not cancel the in-flight ONVIF
// PTZ call (#1256): the handler runs the SOAP request on a detached context.
func TestPTZContextSurvivesRequestCancellation(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/cameras/cam-1/ptz/move", nil)
	reqCtx, cancelReq := context.WithCancel(req.Context())
	cancelReq() // simulate the UI aborting the fetch
	req = req.WithContext(reqCtx)

	ctx, cancel := ptzContext(req)
	defer cancel()
	if err := ctx.Err(); err != nil {
		t.Fatalf("detached PTZ context must stay alive after the request is canceled, got %v", err)
	}
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("detached PTZ context must carry a deadline so a dead camera cannot hang")
	}
}
