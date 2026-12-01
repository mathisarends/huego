package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDirUsesOSDefaultWhenEnvUnset(t *testing.T) {
	_ = os.Unsetenv("HUEGO_CONFIG_DIR")

	base := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("AppData", base)
	case "darwin":
		t.Setenv("HOME", base)
	default:
		t.Setenv("XDG_CONFIG_HOME", base)
	}

	dir, err := Dir()
	if err != nil {
		t.Fatalf("Dir() error = %v", err)
	}
	if !strings.HasPrefix(dir, base) {
		t.Fatalf("Dir() = %q, want it under %q", dir, base)
	}
	if filepath.Base(dir) != "huego" {
		t.Fatalf("Dir() = %q, want it to end in huego", dir)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("Dir() touched %q: %v", dir, err)
	}
}

// isolate keeps a developer's own HUEGO_* variables out of the test.
func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("HUEGO_CONFIG_DIR", t.TempDir())
	for _, name := range []string{"HUEGO_BRIDGE_IP", "HUEGO_APP_KEY", "HUEGO_CLIENT_KEY"} {
		t.Setenv(name, "")
	}
}

func TestSaveAndLoadBridge(t *testing.T) {
	isolate(t)

	want := Bridge{IP: "192.168.1.10", AppKey: "test-app-key", ClientKey: "abc123"}
	if err := SaveBridge(want); err != nil {
		t.Fatalf("SaveBridge() error = %v", err)
	}

	got, err := LoadBridge()
	if err != nil {
		t.Fatalf("LoadBridge() error = %v", err)
	}
	if got != want {
		t.Fatalf("LoadBridge() = %+v, want %+v", got, want)
	}
}

func TestLoadBridgeEnvOverridesFile(t *testing.T) {
	isolate(t)
	if err := SaveBridge(Bridge{IP: "10.0.0.1", AppKey: "file-key"}); err != nil {
		t.Fatalf("SaveBridge() error = %v", err)
	}
	t.Setenv("HUEGO_BRIDGE_IP", "10.0.0.2")
	t.Setenv("HUEGO_APP_KEY", "env-key")

	got, err := LoadBridge()
	if err != nil {
		t.Fatalf("LoadBridge() error = %v", err)
	}
	if got.IP != "10.0.0.2" || got.AppKey != "env-key" {
		t.Fatalf("LoadBridge() = %+v, want env overrides applied", got)
	}
}

func TestLoadBridgeMissingReturnsError(t *testing.T) {
	isolate(t)

	if _, err := LoadBridge(); !errors.Is(err, ErrNotConfigured) {
		t.Fatal("LoadBridge() error = nil, want error for missing bridge config")
	}
}

func TestConfigurationErrorsAndCompleteSettings(t *testing.T) {
	isolate(t)
	path, err := BridgePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBridge(); !errors.Is(err, ErrConfigUnreadable) {
		t.Fatalf("directory at config path: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"{broken", "null", "{}"} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadBridge(); !errors.Is(err, ErrConfigInvalid) {
			t.Fatalf("invalid config %q: %v", data, err)
		}
	}
	t.Setenv("HUEGO_BRIDGE_IP", "127.0.0.1")
	t.Setenv("HUEGO_APP_KEY", "environment-key")
	t.Setenv("HUEGO_CLIENT_KEY", "environment-client-key")
	got, err := LoadBridge()
	if err != nil || got != (Bridge{IP: "127.0.0.1", AppKey: "environment-key", ClientKey: "environment-client-key"}) {
		t.Fatalf("complete environment override: got=%+v err=%v", got, err)
	}
}

func TestReadOnlyConfigAndInterruptedReplacement(t *testing.T) {
	isolate(t)
	dir := filepath.Join(t.TempDir(), "absent")
	t.Setenv("HUEGO_CONFIG_DIR", dir)
	if _, err := LoadBridge(); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("missing config: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read modified config directory: %v", err)
	}
	first := Bridge{IP: "192.168.1.10", AppKey: "first"}
	if err := SaveBridge(first); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".bridge-interrupted.tmp"), []byte("{partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadBridge(); err != nil || got != first {
		t.Fatalf("after interrupted save: got=%+v err=%v", got, err)
	}
	second := Bridge{IP: "192.168.1.11", AppKey: "second"}
	if err := SaveBridge(second); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadBridge(); err != nil || got != second {
		t.Fatalf("after replacement: got=%+v err=%v", got, err)
	}
}

func TestFailedReplacementCleansUpTemporaryFile(t *testing.T) {
	isolate(t)
	path, err := BridgePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SaveBridge(Bridge{IP: "192.168.1.10", AppKey: "test-key"}); err == nil {
		t.Fatal("replaced a directory with a file")
	}
	if staging, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".bridge-*.tmp")); err != nil || len(staging) > 0 {
		t.Fatalf("left a staging file: %v %v", staging, err)
	}
}
