package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mathisarends/huego/internal/hue"
)

func TestCLIProcess(t *testing.T) {
	if os.Getenv("HUEGO_TEST_CLI_PROCESS") != "1" {
		return
	}
	args := slices.Index(os.Args, "--")
	if args < 0 {
		t.Fatal("missing process arguments")
	}
	os.Args = append([]string{"huego"}, os.Args[args+1:]...)
	Execute()
	os.Exit(0)
}

func runCLIProcess(t *testing.T, dir string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
	cmd.Dir = dir
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "HUEGO_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "HUEGO_TEST_CLI_PROCESS=1")
	var out, diagnostics bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diagnostics
	exit := 0
	if err := cmd.Run(); err != nil {
		var failure *exec.ExitError
		if !errors.As(err, &failure) {
			t.Fatal(err)
		}
		exit = failure.ExitCode()
	}
	return strings.ReplaceAll(out.String(), "\r\n", "\n"), strings.ReplaceAll(diagnostics.String(), "\r\n", "\n"), exit
}

func TestJSONFlagAtProcessBoundary(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		args []string
		json bool
	}{
		{[]string{"Desk", "--bogus", "--json"}, true},
		{[]string{"Desk", "--bogus", "--json=true"}, true},
		{[]string{"Desk", "--json=true", "--bogus"}, true},
		{[]string{"Desk", "--bogus", "--json=false"}, false},
		{[]string{"Desk", "--json", "--bogus", "--json=false"}, false},
		{[]string{"Desk", "--json=false", "--bogus", "--json"}, true},
		{[]string{"--", "--json", "extra"}, false},
		{[]string{"--json", "--", "--json=false", "extra"}, true},
		{[]string{"Desk", "--temperature", "--json", "--bogus"}, false},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			out, stderr, exit := runCLIProcess(t, dir, append([]string{"light", "update"}, tc.args...)...)
			if out != "" || exit != exitUsage || json.Valid([]byte(stderr)) != tc.json || stderr == "" {
				t.Fatalf("stdout=%q stderr=%q exit=%d", out, stderr, exit)
			}
			if tc.json && !strings.Contains(stderr, `"code":"usage"`) {
				t.Fatalf("stderr=%q", stderr)
			}
		})
	}
}

func TestNonDataCommandsAndFormatConflict(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"light"}, {"light", "--help", "--json"}, {"--version", "--json"}, {"completion", "bash", "--json"}} {
		out, stderr, exit := runCLIProcess(t, dir, args...)
		if out == "" || json.Valid([]byte(out)) || stderr != "" || exit != 0 {
			t.Fatalf("%v: stdout=%q stderr=%q exit=%d", args, out, stderr, exit)
		}
	}
	for _, args := range [][]string{{"light", "--json"}, {"light", "list", "--json", "--names"}} {
		out, stderr, exit := runCLIProcess(t, dir, args...)
		if out != "" || exit != exitUsage || !strings.Contains(stderr, `"code":"usage"`) {
			t.Fatalf("%v: stdout=%q stderr=%q exit=%d", args, out, stderr, exit)
		}
	}
}

func TestSetupCredentialsAndConfigPathAtProcessBoundary(t *testing.T) {
	const appKey, clientKey = "test-dummy-registration-app-key", "test-dummy-registration-client-key"
	bridge := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api":
			_, _ = fmt.Fprintf(w, `[{"success":{"username":%q,"clientkey":%q}}]`, appKey, clientKey)
		default:
			if r.Header.Get("hue-application-key") != appKey {
				t.Error("expected saved app key")
				http.Error(w, "bad key", http.StatusForbidden)
				return
			}
			if r.URL.Path == "/clip/v2/resource/bridge" {
				_, _ = io.WriteString(w, `{"data":[{"id":"bridge","owner":{"rid":"device","rtype":"device"}}]}`)
			} else {
				_, _ = io.WriteString(w, `{"data":[{"id":"device","metadata":{"name":"Hue Bridge"}}]}`)
			}
		}
	}))
	defer bridge.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("HUEGO_CONFIG_DIR=config\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	address := strings.TrimPrefix(bridge.URL, "https://")
	configPath := filepath.Join("config", "bridge.json")
	for _, extra := range [][]string{nil, {"--json"}} {
		out, stderr, exit := runCLIProcess(t, dir, append([]string{"setup", "--ip", address}, extra...)...)
		for _, secret := range []string{appKey, clientKey} {
			if strings.Contains(out, secret) || strings.Contains(stderr, secret) {
				t.Fatal("setup output contained a credential")
			}
		}
		if exit != 0 || !strings.Contains(out, address) {
			t.Fatalf("setup: stdout=%q stderr=%q exit=%d", out, stderr, exit)
		}
		if len(extra) > 0 {
			var result setupResult
			if json.Unmarshal([]byte(out), &result) != nil || result.ConfigPath != configPath || !strings.Contains(stderr, `"event":"link_button"`) || !json.Valid([]byte(stderr)) {
				t.Fatalf("setup JSON: stdout=%q stderr=%q", out, stderr)
			}
		} else if !strings.Contains(out, configPath) {
			t.Fatalf("setup path missing: %q", out)
		}
		out, stderr, exit = runCLIProcess(t, dir, "bridge", "get", "--json")
		if exit != 0 || stderr != "" || !strings.Contains(out, address) {
			t.Fatalf("bridge get: stdout=%q stderr=%q exit=%d", out, stderr, exit)
		}
	}
}

func TestTypedReadsRejectEmptyAndPartialBridgeErrors(t *testing.T) {
	for _, data := range []string{`[]`, `[{"id":"partial","type":"device"}]`} {
		withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintf(w, `{"data":%s,"errors":[{"description":"partial inventory"}]}`, data)
		}))
		for _, args := range [][]string{{"light", "list"}, {"device", "list"}, {"bridge", "get"}, {"home", "get"}, {"sensor", "get", "missing"}} {
			out, err := execute(t, append(args, "--json")...)
			if err == nil || out != "" {
				t.Fatalf("%v: out=%q err=%v", args, out, err)
			}
			report, exit := classifyError(err)
			if exit != exitError || report.Code != "bridge_error" || len(report.BridgeErrors) != 1 {
				t.Fatalf("%v: report=%+v exit=%d", args, report, exit)
			}
		}
	}
}

func TestAPIJSONBridgeOutcomes(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, code string
	}{
		{http.StatusOK, `not-json`, "invalid_response"},
		{http.StatusOK, `{"errors":[{"description":"rejected part"}],"data":[{"rid":"confirmed","rtype":"light"}]}`, "bridge_error"},
		{http.StatusBadRequest, `{"errors":[{"description":"bad request"}],"data":[]}`, "bridge_error"},
		{http.StatusForbidden, `forbidden`, "unauthorized"},
		{http.StatusCreated, `{"errors":[],"data":[{"rid":"created"}]}`, ""},
	} {
		t.Run(tc.body, func(t *testing.T) {
			withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			out, err := execute(t, "api", "put", "light/x", "{}", "--json")
			code := ""
			if err != nil {
				report, _ := classifyError(err)
				code = report.Code
				if code == "invalid_response" && report.ResponseBody != tc.body {
					t.Fatalf("diagnostic lost invalid response body: %+v", report)
				}
			}
			if code != tc.code || (json.Valid([]byte(tc.body)) && strings.TrimSpace(out) != tc.body) ||
				(!json.Valid([]byte(tc.body)) && out != "") {
				t.Fatalf("stdout=%q code=%q err=%v", out, code, err)
			}
		})
	}
}

func TestAPITextPreservesNonJSONBody(t *testing.T) {
	withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "bridge diagnostics\n")
	}))
	out, err := execute(t, "api", "get", "light")
	if err != nil || out != "bridge diagnostics\n" {
		t.Fatalf("stdout=%q err=%v", out, err)
	}
}

func TestJSONBridgeSelectionDoesNotPrompt(t *testing.T) {
	resetFlags(rootCmd)
	flag := rootCmd.PersistentFlags().Lookup("json")
	if err := flag.Value.Set("true"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = flag.Value.Set("false") })
	prepareCommands()
	bridges := []hue.DiscoveredBridge{{InternalIPAddress: "192.168.1.1"}, {InternalIPAddress: "192.168.1.2"}}
	_, err := selectBridge(setupCmd, bridges)
	if err == nil {
		t.Fatal("expected selection error")
	}
	report, exit := classifyError(err)
	if exit != exitNotFound || report.Code != "ambiguous" || !slices.Equal(report.Bridges, bridges) {
		t.Fatalf("report=%+v exit=%d", report, exit)
	}
}
