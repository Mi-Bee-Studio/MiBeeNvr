package app

import (
	"net"
	"net/http"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
)

func reserveFreeUDPAddr(t *testing.T) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	addr := pc.LocalAddr().String()
	_ = pc.Close()
	return addr
}

// TestBuildAppDeps_GB28181HotRebuildLifecycle verifies that the GB28181 SIP
// server can be enabled, reconfigured, and disabled at runtime via
// onGB28181Changed without a process restart, and tears down cleanly.
func TestBuildAppDeps_GB28181HotRebuildLifecycle(t *testing.T) {
	cfg, configPath := minimalConfig(t)
	cfg.APIKeys = []config.APIKeyConfig{{Name: "test", Key: "mbv_gbhot"}}
	cfg.GB28181.Enabled = false

	deps, cleanup, err := buildAppDeps(cfg, configPath)
	if err != nil {
		t.Fatalf("buildAppDeps: %v", err)
	}
	defer func() {
		cfg.GB28181.Enabled = false
		_ = deps.onGB28181Changed()
		cleanup()
	}()

	if deps.gb28181Server != nil || deps.gb28181DevMgr != nil {
		t.Fatal("expected nil GB28181 stack when initially disabled")
	}

	// Enable GB28181 at runtime on a free UDP port.
	addr1 := reserveFreeUDPAddr(t)
	cfg.GB28181.Enabled = true
	cfg.GB28181.SIPListen = addr1
	cfg.GB28181.SIPTransport = "udp"
	cfg.GB28181.ServerID = "34020000002000000001"
	cfg.GB28181.Realm = "3402000000"
	cfg.GB28181.Password = "12345678"
	if err := deps.onGB28181Changed(); err != nil {
		t.Fatalf("hot enable gb28181 on %s: %v", addr1, err)
	}
	if deps.gb28181Server == nil || deps.gb28181DevMgr == nil || deps.gbSnapMgr == nil {
		t.Fatal("expected live GB28181 stack after hot enable")
	}
	firstSrv := deps.gb28181Server

	// Live routes reflect the rebuilt runtime immediately.
	req := newRequest(http.MethodGet, "/api/gb28181/devices")
	req.Header.Set("Authorization", "Bearer mbv_gbhot")
	rec := serve(deps.router, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/gb28181/devices, got %d %q", rec.Code, rec.Body.String())
	}

	// Rebind onto a second address at runtime.
	addr2 := reserveFreeUDPAddr(t)
	cfg.GB28181.SIPListen = addr2
	cfg.GB28181.Realm = "3402000001"
	if err := deps.onGB28181Changed(); err != nil {
		t.Fatalf("hot rebind gb28181 to %s: %v", addr2, err)
	}
	if deps.gb28181Server == nil || deps.gb28181Server == firstSrv {
		t.Fatal("expected a rebuilt GB28181 server instance after hot rebind")
	}

	// Disable at runtime: server stopped and all pointers cleared.
	cfg.GB28181.Enabled = false
	if err := deps.onGB28181Changed(); err != nil {
		t.Fatalf("hot disable gb28181: %v", err)
	}
	if deps.gb28181Server != nil || deps.gb28181DevMgr != nil || deps.gbSnapMgr != nil {
		t.Fatalf("expected nil GB28181 stack after hot disable (srv=%v dev=%v snap=%v)",
			deps.gb28181Server, deps.gb28181DevMgr, deps.gbSnapMgr)
	}
	// Public snapshot upload route gracefully rejects when GB28181 is disabled.
	upReq := newRequest(http.MethodPost, "/api/gb28181/snapshot/upload?session=nosuch")
	upRec := serve(deps.router, upReq)
	if upRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on snapshot upload when GB28181 disabled, got %d %q", upRec.Code, upRec.Body.String())
	}
}
