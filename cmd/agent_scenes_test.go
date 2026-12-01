package cmd

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/mathisarends/huego/internal/config"
	"github.com/mathisarends/huego/internal/hue"
)

func TestSceneLocalValidationRunsBeforeConfig(t *testing.T) {
	original := newClient
	t.Cleanup(func() { newClient = original })
	newClient = func() (*hue.Client, error) {
		t.Error("attempted to load configuration")
		return nil, errors.New("configuration should not be read")
	}
	for _, args := range [][]string{
		{"update", "Unknown", "--speed", "2"},
		{"update", "Unknown", "--brightness", "Desk"},
		{"update", "Unknown", "--brightness", "Desk=NaN"},
		{"update", "Unknown", "--color", "Desk=#000000"},
		{"update", "Unknown", "--actions", "null"},
		{"update", "Unknown", "--actions", "[] {}"},
		{"update", "Unknown", "--actions", "[]"},
		{"update", "Unknown", "--replace-actions"},
		{"update", "Unknown"},
		{"create", "New", "--room", "Unknown", "--brightness", "Desk=101"},
		{"create", "New", "--room", "Unknown", "--palette", "black", "--capture"},
	} {
		out, err := execute(t, append([]string{"scene"}, args...)...)
		if err == nil || out != "" {
			t.Fatalf("%v: stdout=%q err=%v", args, out, err)
		}
		if report, exit := classifyError(err); exit != exitUsage || report.Code != "usage" {
			t.Fatalf("%v: report=%+v exit=%d", args, report, exit)
		}
	}
}

func TestSceneCreateAndRenameReportConsistentCollisions(t *testing.T) {
	other := strings.Replace(storedScene, sceneEditID, "another-id", 1)
	other = strings.Replace(other, "Reading", "Evening", 1)
	b := sceneBridge{scene: storedScene}
	withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/clip/v2/resource/scene" {
			_, _ = io.WriteString(w, `{"data":[`+storedScene+`,`+other+`]}`)
			return
		}
		b.serve(w, r)
	}))
	for _, args := range [][]string{
		{"create", " evening ", "--room", "Office", "--on", "Desk"},
		{"update", "Reading", "--name", "EVENING"},
	} {
		_, err := execute(t, append([]string{"scene"}, args...)...)
		if err == nil || len(b.writes) != 0 {
			t.Fatalf("%v: err=%v writes=%v", args, err, b.writes)
		}
		report, exit := classifyError(err)
		if report.Code != "already_exists" || exit != exitError || len(report.Candidates) != 1 || report.Candidates[0] != "another-id" {
			t.Fatalf("%v: report=%+v exit=%d", args, report, exit)
		}
	}
	if _, err := execute(t, "scene", "update", "Reading", "--name", "Reading"); err != nil || len(b.writes) != 1 {
		t.Fatalf("same-name rename: err=%v writes=%v", err, b.writes)
	}
}

func TestStoredSceneActionsAcceptNamesAndPreserveUnknownFields(t *testing.T) {
	const definition = `{"id":"` + sceneEditID + `","metadata":{"name":"Reading"},"group":{"rid":"g","rtype":"room"},"actions":[{"target":{"rid":"a","rtype":"light"},"action":{"future_feature":{"value":9007199254740993,"other":true}}},{"target":{"rid":"retired","rtype":"light"},"action":{"opaque":1}}]}`
	b := sceneBridge{scene: definition}
	withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/clip/v2/resource/light" {
			_, _ = io.WriteString(w, `{"data":`+strings.Replace(sceneEditLights, `"name":"Desk"`, `"name":"Desk Lamp"`, 1)+`}`)
			return
		}
		b.serve(w, r)
	}))
	for _, tc := range []struct {
		args             []string
		contains, absent []string
	}{
		{[]string{"create", "Copy", "--room", "Office"}, []string{`"rid":"a"`, `"rid":"b"`}, []string{"retired"}},
		{[]string{"update", "Reading"}, []string{`"rid":"a"`, `"rid":"b"`, `"rid":"retired"`, `"other":false`, `"value":9007199254740993`}, nil},
		{[]string{"update", "Reading", "--replace-actions"}, []string{`"rid":"a"`, `"rid":"b"`}, []string{"retired"}},
	} {
		input := `[
			{"target":{"rid":"Desk Lamp","rtype":"light"},"action":{"future_feature":{"other":false},"on":{"on":false}}},
			{"target":{"rid":"b","rtype":"light"},"action":{"on":{"on":true}}}
		]`
		rootCmd.SetIn(strings.NewReader(input))
		t.Cleanup(func() { rootCmd.SetIn(nil) })
		args := append(append([]string{"scene"}, tc.args...), "--actions", "-")
		if _, err := execute(t, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		body, err := json.Marshal(b.writes[len(b.writes)-1].body)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range tc.contains {
			if !strings.Contains(string(body), want) {
				t.Errorf("%v: body %s is missing %q", args, body, want)
			}
		}
		for _, unwanted := range tc.absent {
			if strings.Contains(string(body), unwanted) {
				t.Errorf("%v: unexpected %q in %s", args, unwanted, body)
			}
		}
	}
	out, err := execute(t, "scene", "get", "Reading", "--json")
	if err != nil || !strings.Contains(out, "9007199254740993") {
		t.Fatalf("scene get lost precision: %s %v", out, err)
	}
}

func TestSceneConcurrentWriterCanStillWinBetweenReadAndWrite(t *testing.T) {
	var mu sync.Mutex
	current := storedScene
	cliWriting, externalDone := make(chan struct{}), make(chan struct{})
	bridge := &sceneBridge{scene: storedScene}
	client := newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			mu.Lock()
			bridge.scene = current
			bridge.serve(w, r)
			mu.Unlock()
			return
		}
		var andThen string
		if r.URL.Query().Get("external") == "true" {
			andThen = strings.Replace(storedScene, "retired", "external-change", 1)
		} else {
			close(cliWriting)
			<-externalDone
			body, _ := io.ReadAll(r.Body)
			andThen = string(body)
		}
		mu.Lock()
		current = andThen
		mu.Unlock()
		_, _ = io.WriteString(w, `{"data":[{"rid":"`+sceneEditID+`","rtype":"scene"}]}`)
	})
	withClient(t, client)
	competingClient := hue.NewClient(config.Bridge{IP: client.Host(), AppKey: "test-app-key"})
	external := make(chan error, 1)
	go func() {
		defer close(externalDone)
		select {
		case <-cliWriting:
		case <-t.Context().Done():
			external <- t.Context().Err()
			return
		}
		_, err := competingClient.Raw(t.Context(), http.MethodPut, "scene/"+sceneEditID+"?external=true", []byte(`{"actions":[]}`))
		external <- err
	}()
	if _, err := execute(t, "scene", "update", "Reading", "--off", "Desk"); err != nil {
		t.Fatal(err)
	}
	if err := <-external; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Contains(current, "external-change") || !strings.Contains(current, "retired") {
		t.Fatalf("blind full-array PUT did not illustrate the lost update: %s", current)
	}
}

func TestLiveAndSavedFlagsShareColorAndPowerRules(t *testing.T) {
	for _, tc := range []struct {
		name        string
		live, saved []string
		ok          bool
	}{
		{"color and brightness", []string{"--color", "#400000", "--brightness", "50"}, []string{"--color", "Desk=#400000", "--brightness", "Desk=50"}, true},
		{"white temperature", []string{"--temperature", "3000"}, []string{"--temperature", "Desk=3000"}, true},
		{"white and color conflict", []string{"--temperature", "3000", "--color", "red"}, []string{"--temperature", "Desk=3000", "--color", "Desk=red"}, false},
		{"effect and color conflict", []string{"--effect", "candle", "--color", "red"}, []string{"--effect", "Desk=candle", "--color", "Desk=red"}, false},
		{"black name", []string{"--color", "black"}, []string{"--color", "Desk=black"}, false},
		{"black rgb", []string{"--color", "#000000"}, []string{"--color", "Desk=#000000"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bridge := newRecordingBridge(t, nil)
			bridge.use(t)
			_, err := execute(t, append([]string{"light", "update", plainLightID}, tc.live...)...)
			if (err == nil) != tc.ok || !tc.ok && len(bridge.order) != 0 {
				t.Fatalf("live: err=%v requests=%v", err, bridge.order)
			}
			b := &sceneBridge{scene: storedScene}
			withClient(t, newFakeClient(t, b.serve))
			for _, args := range [][]string{{"scene", "create", "New", "--room", "Office"}, {"scene", "update", "Reading"}} {
				_, err := execute(t, append(args, tc.saved...)...)
				if (err == nil) != tc.ok {
					t.Fatalf("%v: err=%v", args, err)
				}
			}
			if tc.ok {
				patch := bridge.puts["light/"+plainLightID]
				body, _ := json.Marshal(patch)
				var live map[string]any
				_ = json.Unmarshal(body, &live)
				for _, write := range b.writes {
					actions := write.body["actions"].([]any)
					action := actions[0].(map[string]any)["action"].(map[string]any)
					for key, value := range live {
						got, _ := json.Marshal(action[key])
						want, _ := json.Marshal(value)
						if string(got) != string(want) {
							t.Errorf("%s: saved %s=%s, live %s", write.method, key, got, want)
						}
					}
				}
			} else if b.reads != 0 || len(b.writes) != 0 {
				t.Errorf("invalid input reached the bridge: %+v", b)
			}
		})
	}
}
