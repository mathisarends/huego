package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/mathisarends/huego/internal/config"
	"github.com/mathisarends/huego/internal/hue"
)

func TestClassifyError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode string
		wantExit int
	}{
		{"usage", usagef("bad input"), "usage", exitUsage},
		{"not found", &hue.ResourceNotFoundError{Message: "no light named x"}, "not_found", exitNotFound},
		{"ambiguous", &hue.AmbiguousNameError{ResourceType: "light", Name: "x", Candidates: []string{"a", "b"}}, "ambiguous", exitNotFound},
		{"not configured", config.ErrNotConfigured, "not_configured", exitAuth},
		{"unreadable configuration", config.ErrConfigUnreadable, "config_unreadable", exitError},
		{"invalid configuration", config.ErrConfigInvalid, "config_invalid", exitError},
		{"unauthorized", &hue.APIError{StatusCode: http.StatusForbidden}, "unauthorized", exitAuth},
		{"missing resource", &hue.APIError{StatusCode: http.StatusNotFound}, "not_found", exitNotFound},
		{"bridge", &hue.APIError{StatusCode: http.StatusInternalServerError}, "bridge_error", exitError},
		{"partial", &hue.ResponseErrorList{Operation: "update lights", Errors: []hue.ResponseError{{Description: "some lights failed"}}}, "bridge_error", exitError},
		{"unreachable", fmt.Errorf("get: %w", &net.OpError{Op: "dial", Err: errors.New("connection refused")}), "unreachable", exitUnreachable},
		{"other", errors.New("boom"), "error", exitError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report, exit := classifyError(tt.err)
			if report.Code != tt.wantCode || exit != tt.wantExit {
				t.Fatalf("classifyError() = %q, %d; want %q, %d", report.Code, exit, tt.wantCode, tt.wantExit)
			}
		})
	}
}

func TestReportErrorJSONIncludesCandidates(t *testing.T) {
	var buf bytes.Buffer
	exit := reportError(&buf, &hue.AmbiguousNameError{ResourceType: "scene", Name: "Relax", Candidates: []string{"scene-1", "scene-2"}}, true)

	var report errorReport
	if err := json.Unmarshal(buf.Bytes(), &report); err != nil {
		t.Fatalf("output %q is not JSON: %v", buf.String(), err)
	}
	if exit != exitNotFound || report.Code != "ambiguous" || len(report.Candidates) != 2 {
		t.Fatalf("report = %+v, exit = %d; want ambiguous with 2 candidates", report, exit)
	}
}

func TestUsageErrorsFromCobra(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"light", "update"}, "usage: huego light update <target>"},
		{[]string{"light", "updat", "Desk"}, `did you mean update?`},
		{[]string{"lamp"}, `unknown command "lamp"`},
		{[]string{"light", "update", "Desk", "--bogus"}, "unknown flag"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			_, err := execute(t, tt.args...)
			var usage usageError
			if !errors.As(err, &usage) {
				t.Fatalf("error = %v (%T), want a usage error", err, err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %q, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestSceneCreateScopeErrorsAreUsageErrors(t *testing.T) {
	for _, flags := range [][]string{nil, {"--room", "Office", "--zone", "Upstairs"}} {
		_, err := execute(t, append([]string{"scene", "create", "New", "--capture", "--json"}, flags...)...)
		if err == nil {
			t.Fatal("expected invalid scope")
		}
		if report, code := classifyError(err); code != exitUsage || report.Code != "usage" {
			t.Errorf("%v: %v, %d", flags, report, code)
		}
	}
}

func TestGroupHelpListsOnlySubcommandUsage(t *testing.T) {
	out, err := execute(t, "light", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "huego light [flags]") || !strings.Contains(out, "huego light [command]") {
		t.Errorf("light --help usage:\n%s", out)
	}

	out, err = execute(t, "light", "update", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "huego light update <target> [flags]") {
		t.Errorf("light update --help usage:\n%s", out)
	}
}

func TestUnreachableBridgeExitsWithCode5(t *testing.T) {
	withClient(t, hue.NewClient(config.Bridge{IP: "127.0.0.1:1", AppKey: "test-app-key"}))

	_, err := execute(t, "light", "list", "--json")
	var buf bytes.Buffer
	if exit := reportError(&buf, err, true); exit != exitUnreachable {
		t.Fatalf("exit = %d for %v, want %d", exit, err, exitUnreachable)
	}
	var report errorReport
	if err := json.Unmarshal(buf.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(report.Error, "cannot reach the Hue bridge at 127.0.0.1:1:") || strings.Contains(report.Error, "https://") {
		t.Errorf("error = %q, want the bridge address without the request URL", report.Error)
	}

	buf.Reset()
	_ = reportError(&buf, err, false)
	if !strings.HasPrefix(buf.String(), "error: cannot reach") {
		t.Errorf("plain error = %q", buf.String())
	}
}

func TestWantsJSONSeesTheFlagBeforeParsingFails(t *testing.T) {
	orig := os.Args
	t.Cleanup(func() { os.Args = orig })
	resetFlags(rootCmd)

	os.Args = []string{"huego", "light", "update", "--bogus", "--json"}
	if !wantsJSON(rootCmd) {
		t.Error("wantsJSON = false with --json after a bad flag")
	}
	os.Args = []string{"huego", "light", "list"}
	if wantsJSON(rootCmd) {
		t.Error("wantsJSON = true without --json")
	}
}
