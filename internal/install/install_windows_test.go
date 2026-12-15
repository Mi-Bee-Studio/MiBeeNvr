//go:build windows

package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

// helperMode idles forever when the test binary is re-executed as a
// stand-in "running server" (GO_INSTALL_TEST_HELPER=1). A plain select{}
// would trip the runtime's deadlock detector, so sleep in a loop.
func helperMode() {
	for {
		time.Sleep(time.Hour)
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("GO_INSTALL_TEST_HELPER") == "1" {
		helperMode()
	}
	os.Exit(m.Run())
}

// TestShortcutRoundtrip exercises the raw-vtable .lnk writer against the
// shell itself: create a shortcut, read it back through IShellLinkW and
// verify the target. Runs only on windows hosts (CI's linux runner skips the
// file entirely).
func TestShortcutRoundtrip(t *testing.T) {
	dir := t.TempDir()
	lnk := filepath.Join(dir, "test.lnk")
	target := `C:\Windows\System32\notepad.exe`

	if err := createShortcut(lnk, target, `-config "C:\some dir\mibee-nvr.yaml"`,
		`C:\some dir`, "test shortcut", target+",0"); err != nil {
		t.Fatalf("createShortcut: %v", err)
	}
	if fi, err := os.Stat(lnk); err != nil || fi.Size() < 200 {
		t.Fatalf("shortcut not written: %v %v", fi, err)
	}
	got, err := ReadShortcutPath(lnk)
	if err != nil {
		t.Fatalf("ReadShortcutPath: %v", err)
	}
	if !strings.EqualFold(got, target) {
		t.Fatalf("shortcut target = %q, want %q", got, target)
	}
}

func TestRegistryRoundtrip(t *testing.T) {
	const key = `Software\MiBeeNvrInstallTest`
	k, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if err := k.SetStringValue("DisplayName", "MiBee NVR"); err != nil {
		t.Fatalf("SetStringValue: %v", err)
	}
	if err := k.SetDWordValue("NoModify", 1); err != nil {
		t.Fatalf("SetDWordValue: %v", err)
	}
	_ = k.Close()

	k2, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("OpenKey: %v", err)
	}
	defer k2.Close()
	if s, _, err := k2.GetStringValue("DisplayName"); err != nil || s != "MiBee NVR" {
		t.Fatalf("DisplayName = %q, %v", s, err)
	}
	if d, _, err := k2.GetIntegerValue("NoModify"); err != nil || d != 1 {
		t.Fatalf("NoModify = %d, %v", d, err)
	}
	_ = k2.Close()
	if err := registry.DeleteKey(registry.CURRENT_USER, key); err != nil {
		t.Fatalf("DeleteKey: %v", err)
	}
}

// TestOtherNvrProcessExists exercises the positive identification behind the
// ARP uninstall gate (#1396): a process named mibee-nvr.exe must be found in
// the Toolhelp snapshot, the test binary's own process must not count, and a
// killed helper must drop out of the view.
func TestOtherNvrProcessExists(t *testing.T) {
	if otherNvrProcessExists() {
		t.Skip("a mibee-nvr.exe is already running on this host; cannot assert absence")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	// Toolhelp reports the image name, so the stand-in must literally be
	// named mibee-nvr.exe: copy the test binary under that name.
	helper := filepath.Join(t.TempDir(), "mibee-nvr.exe")
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatalf("read test binary: %v", err)
	}
	if err := os.WriteFile(helper, b, 0o755); err != nil {
		t.Fatalf("copy test binary: %v", err)
	}

	cmd := exec.Command(helper)
	cmd.Env = append(os.Environ(), "GO_INSTALL_TEST_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	// The snapshot is a point-in-time view; poll briefly for the helper to
	// surface in it.
	found := false
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if otherNvrProcessExists() {
			found = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !found {
		t.Fatal("helper named mibee-nvr.exe not detected in the process list")
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("kill helper: %v", err)
	}
	_, _ = cmd.Process.Wait()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if !otherNvrProcessExists() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("killed helper still visible to otherNvrProcessExists")
}
