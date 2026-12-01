package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeDotEnv(t *testing.T, contents string) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(contents), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
}

func TestLoadDotEnvReadsSupportedValuesWithoutChangingEnvironment(t *testing.T) {
	writeDotEnv(t, "HUEGO_BRIDGE_IP=192.168.1.20\n")
	t.Setenv("HUEGO_BRIDGE_IP", "")
	if err := os.Unsetenv("HUEGO_BRIDGE_IP"); err != nil {
		t.Fatal(err)
	}
	values, err := loadDotEnv()
	if err != nil || setting(values, "HUEGO_BRIDGE_IP") != "192.168.1.20" || os.Getenv("HUEGO_BRIDGE_IP") != "" {
		t.Fatalf("loadDotEnv = %v, %v", values, err)
	}
}

func TestLoadDotEnvDoesNotOverrideExisting(t *testing.T) {
	writeDotEnv(t, "HUEGO_APP_KEY=from-dotenv\n")
	t.Setenv("HUEGO_APP_KEY", "from-environment")

	values, err := loadDotEnv()
	if err != nil {
		t.Fatal(err)
	}
	if got := setting(values, "HUEGO_APP_KEY"); got != "from-environment" {
		t.Fatalf("HUEGO_APP_KEY = %q, want from-environment to win over .env", got)
	}
}

func TestLoadDotEnvSkipsCommentsAndBlankLines(t *testing.T) {
	writeDotEnv(t, "# a comment\n\nHUEGO_CLIENT_KEY=\"quoted-value\"\n")
	values, err := loadDotEnv()
	if err != nil {
		t.Fatal(err)
	}
	if got := values["HUEGO_CLIENT_KEY"]; got != "quoted-value" {
		t.Fatalf("HUEGO_CLIENT_KEY = %q, want quoted-value with quotes trimmed", got)
	}
}

func TestLoadDotEnvIgnoresMissingFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if values, err := loadDotEnv(); err != nil || len(values) != 0 {
		t.Fatalf("loadDotEnv = %v, %v", values, err)
	}
}

func TestLoadBridgeReportsDotenvReadError(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir(".env", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBridge(); !errors.Is(err, ErrConfigUnreadable) {
		t.Fatalf("LoadBridge = %v", err)
	}
}

func TestLoadBridgeIgnoresUnrelatedDotenvSettings(t *testing.T) {
	writeDotEnv(t, "# comment\ninvalid line\nHUEGO_BRIDGE_IP=192.168.1.20\nHUEGO_APP_KEY=test-key\nHUEGO_TEST_UNRELATED=unexpected\n")
	for _, name := range []string{"HUEGO_BRIDGE_IP", "HUEGO_APP_KEY", "HUEGO_TEST_UNRELATED"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	got, err := LoadBridge()
	if err != nil || got.IP != "192.168.1.20" || got.AppKey != "test-key" {
		t.Fatalf("bridge=%+v err=%v", got, err)
	}
	if _, ok := os.LookupEnv("HUEGO_TEST_UNRELATED"); ok {
		t.Fatal("unrelated setting changed the process environment")
	}
}
