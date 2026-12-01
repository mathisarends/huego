package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestEventIDsAndNamesAcrossReconnect(t *testing.T) {
	var streams atomic.Int32
	bridge := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/eventstream/clip/v2" {
			name := "Before rename"
			if streams.Load() > 1 {
				name = "After rename"
			}
			_, _ = fmt.Fprintf(w, `{"data":[{"id":"l1","type":"light","metadata":{"name":%q}}]}`, name)
			return
		}
		attempt := streams.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: [{\"creationtime\":\"2026-10-24T10:00:00Z\",\"id\":\"e%d\",\"type\":\"update\",\"data\":[{\"id\":\"l1\",\"type\":\"light\"}]}]\n\n", attempt)
		w.(http.Flusher).Flush()
		if attempt == 2 {
			<-r.Context().Done()
		}
	}))
	defer bridge.Close()
	dir := t.TempDir()
	address := strings.TrimPrefix(bridge.URL, "https://")
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("HUEGO_BRIDGE_IP="+address+"\nHUEGO_APP_KEY=fake-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, stderr, exit := runCLIProcess(t, dir, "events", "--limit", "2", "--timeout", "8s", "--json")
	records := strings.Split(strings.TrimSpace(out), "\n")
	if exit != 0 || len(records) != 2 || !json.Valid([]byte(stderr)) || !strings.Contains(stderr, `"event":"reconnecting"`) {
		t.Fatalf("stdout=%q stderr=%q exit=%d", out, stderr, exit)
	}
	for i, name := range []string{"Before rename", "After rename"} {
		var line eventLine
		if err := json.Unmarshal([]byte(records[i]), &line); err != nil || line.ID != "l1" || line.EventID != fmt.Sprintf("e%d", i+1) || line.Name != name {
			t.Fatalf("record=%+v err=%v", line, err)
		}
	}
}

func TestBoundedEventQueriesSeparateEmptyAndUnavailableStreams(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/eventstream/clip/v2" {
				_, _ = io.WriteString(w, ": keepalive\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				return
			}
			_, _ = io.WriteString(w, `{"data":[]}`)
		}))
		out, err := execute(t, "events", "--timeout", "450ms", "--type", "future_resource", "--json")
		if err != nil || out != "" {
			t.Fatalf("out=%q err=%v", out, err)
		}
	})
	t.Run("transient failure", func(t *testing.T) {
		withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		}))
		out, err := execute(t, "events", "--timeout", "450ms", "--json")
		if err == nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"event":"reconnecting"`) {
			t.Fatalf("out=%q err=%v", out, err)
		}
		if report, _ := classifyError(err); report.Code != "bridge_error" {
			t.Fatalf("error report=%+v", report)
		}
	})
	t.Run("permanent failure", func(t *testing.T) {
		var requests atomic.Int32
		withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			http.NotFound(w, r)
		}))
		out, err := execute(t, "events", "--timeout", "2s", "--json")
		if err == nil || out != "" || requests.Load() != 1 {
			t.Fatalf("out=%q err=%v requests=%d", out, err, requests.Load())
		}
		if report, _ := classifyError(err); report.Code != "not_found" {
			t.Fatalf("report=%+v", report)
		}
	})
}

func TestUnreachableNameLookupDoesNotPreventEventDelivery(t *testing.T) {
	withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/eventstream/clip/v2" {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
			return
		}
		_, _ = io.WriteString(w, "data: [{\"id\":\"e1\",\"type\":\"update\",\"data\":[{\"id\":\"x\",\"type\":\"future_resource\"}]}]\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	out, err := execute(t, "events", "--limit", "1", "--timeout", "3s", "--type", "future_resource", "--json")
	if err != nil || !strings.Contains(out, `"event":"names_unavailable"`) || !strings.Contains(out, `"event_id":"e1"`) || strings.Contains(out, `"name":`) {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestMalformedEventsBackOffAcrossSuccessfulConnections(t *testing.T) {
	var requests atomic.Int32
	withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/eventstream/clip/v2" {
			requests.Add(1)
			_, _ = io.WriteString(w, "data: malformed payload\n\n")
			return
		}
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	out, err := execute(t, "events", "--timeout", "2400ms", "--json")
	if err == nil || requests.Load() != 2 || !strings.Contains(out, `"retry_after_ms":1000`) || !strings.Contains(out, `"retry_after_ms":2000`) {
		t.Fatalf("out=%q err=%v requests=%d", out, err, requests.Load())
	}
}

func TestOutputFailureStopsEventWatch(t *testing.T) {
	var streams atomic.Int32
	withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/eventstream/clip/v2" {
			streams.Add(1)
			_, _ = io.WriteString(w, "data: [{\"id\":\"e1\",\"type\":\"update\",\"data\":[{\"id\":\"x\",\"type\":\"light\"},{\"id\":\"y\",\"type\":\"light\"}]}]\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		if r.URL.Path == "/clip/v2/resource" {
			_, _ = io.WriteString(w, `{"data":[]}`)
			return
		}
		homeFixture(t)(w, r)
	}))
	for _, args := range [][]string{
		{"events", "--json", "--timeout", "4s"},
		{"events", "--timeout", "4s"},
	} {
		w := &oneLineWriter{}
		err := executeContext(t, context.Background(), w, args...)
		if !errors.Is(err, errOutputClosed) || !strings.Contains(w.buf.String(), "\n") {
			t.Fatalf("%v: err=%v out=%q", args, err, w.buf.String())
		}
	}
	if streams.Load() != 2 {
		t.Fatalf("stream connected %d times across two runs", streams.Load())
	}
}
