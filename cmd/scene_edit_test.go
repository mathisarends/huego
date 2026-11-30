package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const (
	sceneEditID     = "01234567-89ab-cdef-0123-456789abcdef"
	sceneEditGroup  = `{"id":"g","metadata":{"name":"Office"},"children":[{"rid":"d","rtype":"device"},{"rid":"b","rtype":"light"}]}`
	sceneEditLights = `[
 {"id":"a","owner":{"rid":"d"},"metadata":{"name":"Desk"},"on":{"on":false},"dimming":{"brightness":12,"min_dim_level":1},"color":{"xy":{"x":0.2,"y":0.3},"gamut_type":"C"},"color_temperature":{"mirek":250,"mirek_valid":true,"mirek_schema":{"mirek_minimum":200,"mirek_maximum":400}},"effects":{"status":"no_effect","effect_values":["candle","no_effect"]}},
 {"id":"b","metadata":{"name":"Strip"},"on":{"on":true},"gradient":{"mode":"interpolated_palette","points":[{"color":{"xy":{"x":0.2,"y":0.3}}},{"color":{"xy":{"x":0.4,"y":0.5}}}],"points_capable":5},"effects_v2":{"action":{"effect_values":["sparkle"]},"status":{"effect":"sparkle","parameters":{"speed":0.4}}}},
 {"id":"outside","metadata":{"name":"Desk"}}
]`
)
const storedScene = `{"id":"` + sceneEditID + `","metadata":{"name":"Reading","appdata":"saved"},"group":{"rid":"g","rtype":"room"},"actions":[{"target":{"rid":"a","rtype":"light"},"action":{"on":{"on":true},"color":{"xy":{"x":0.1,"y":0.2}},"future_feature":{"value":5}}},{"target":{"rid":"retired","rtype":"light"},"action":{"gradient":{"mode":"old"}}}],"palette":{"color":[]},"auto_dynamic":false,"speed":0.4,"status":{"active":"inactive"}} `

type (
	sceneWriteRequest struct {
		method, path string
		body         map[string]any
	}
	sceneBridge struct {
		scene                                 string
		readError, writeError, changeOnReread bool
		reads                                 int
		writes                                []sceneWriteRequest
	}
)

func (b *sceneBridge) serve(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/clip/v2/resource/")
	if r.Method == "GET" {
		var data string
		switch path {
		case "room", "room/g", "zone", "zone/g":
			data = "[" + sceneEditGroup + "]"
		case "light":
			data = sceneEditLights
			if b.readError {
				_, _ = fmt.Fprintf(w, `{"data":%s,"errors":[{"description":"partial inventory"}]}`, data)
				return
			}
		case "scene", "scene/" + sceneEditID:
			data = "[" + b.scene + "]"
			if path != "scene" {
				b.reads++
				if b.changeOnReread && b.reads > 1 {
					data = strings.Replace(data, "retired", "new-light", 1)
				}
			}
		default:
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintf(w, `{"data":%s,"errors":[]}`, data)
		return
	}
	req := sceneWriteRequest{method: r.Method, path: path}
	if r.Method != "DELETE" {
		if err := json.NewDecoder(r.Body).Decode(&req.body); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
	}
	b.writes = append(b.writes, req)
	if b.writeError {
		_, _ = io.WriteString(w, `{"errors":[{"description":"rejected scene change"}],"data":[]}`)
		return
	}
	_, _ = io.WriteString(w, `{"errors":[],"data":[{"rtype":"scene","rid":"new-id"}]}`)
}

func TestSceneEditWrites(t *testing.T) {
	for _, tc := range []struct {
		name, method, path string
		args               []string
		contains, absent   []string
	}{
		{"snapshot", "POST", "scene", []string{"create", "Evening", "--room", "Office", "--capture"}, []string{`"name":"Evening"`, `"on":false`, `"brightness":12`, `"mirek":250`, `"gradient"`, `"effects_v2":{"action":{"effect":"sparkle","parameters":{"speed":0.4}}}`}, []string{"min_dim_level", "points_capable", "mirek_valid", "gamut_type", "outside"}},
		{"new multi-light scene", "POST", "scene", []string{"create", "Color", "--zone", "Office", "--on", "Desk", "--off", "Strip", "--color", "Desk=red", "--brightness", "a=45", "--transition", "Desk=2", "--effect", "Desk=candle"}, []string{`"rtype":"zone"`, `"duration":2000`, `"on":true`, `"brightness":45`, `"effect":"candle"`, `"color"`}, []string{"gradient", "sparkle", "color_temperature", "outside"}},
		{"positive brightness turns on", "POST", "scene", []string{"create", "Evening", "--room", "Office", "--brightness", "Desk=40"}, []string{`"on":true`, `"brightness":40`}, nil},
		{"explicit off with brightness", "POST", "scene", []string{"create", "Evening", "--room", "Office", "--brightness", "Desk=40", "--off", "Desk"}, []string{`"on":false`, `"brightness":40`}, nil},
		{"zero turns off", "PUT", "scene/" + sceneEditID, []string{"update", "Reading", "--brightness", "Desk=0"}, []string{`"on":false`}, []string{`"dimming"`}},
		{"separate boolean value", "PUT", "scene/" + sceneEditID, []string{"update", "Reading", "--auto-dynamic", "false"}, []string{`"auto_dynamic":false`}, nil},
		{"update playback", "PUT", "scene/" + sceneEditID, []string{"update", "Reading", "--name", "Evening", "--palette", "gold,pink", "--speed", "0", "--auto-dynamic=false"}, []string{`"speed":0`, `"auto_dynamic":false`, `"name":"Evening"`, `"palette"`}, []string{"actions", "group"}},
		{"recapture", "PUT", "scene/" + sceneEditID, []string{"update", "Reading", "--capture"}, []string{`"rid":"b"`, `"effect":"sparkle"`}, []string{"metadata", "retired"}},
		{"edit one", "PUT", "scene/" + sceneEditID, []string{"update", "Reading", "--temperature", "Desk=3000", "--off", "Desk", "--effect", "Desk=none"}, []string{`"future_feature":{"value":5}`, `"gradient":{"mode":"old"}`, `"on":false`, `"effect":"no_effect"`, `"color_temperature"`}, []string{`"color":`, "palette"}},
		{"add one", "PUT", "scene/" + sceneEditID, []string{"update", "Reading", "--effect", "Strip=sparkle"}, []string{`"rid":"b"`, `"effects_v2":{"action":{"effect":"sparkle"}}`}, nil},
		{"remove", "PUT", "scene/" + sceneEditID, []string{"update", "Reading", "--remove-light", "retired"}, []string{"future_feature"}, []string{"retired"}},
		{"clone", "POST", "scene", []string{"create", "Copy", "--from", "Reading"}, []string{`"appdata":"saved"`, `"auto_dynamic":false`, `"speed":0.4`, `"name":"Copy"`, "future_feature"}, []string{"status", sceneEditID}},
		{"delete", "DELETE", "scene/" + sceneEditID, []string{"delete", "Reading"}, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := sceneBridge{scene: storedScene}
			withClient(t, newFakeClient(t, b.serve))
			out, err := execute(t, append(append([]string{"scene"}, tc.args...), "--json")...)
			if err != nil || !strings.Contains(out, "new-id") {
				t.Fatalf("output %s, error %v", out, err)
			}
			if len(b.writes) != 1 {
				t.Fatalf("writes: %+v", b.writes)
			}
			w := b.writes[0]
			if w.method != tc.method || w.path != tc.path {
				t.Fatalf("unexpected request %+v", w)
			}
			body, _ := json.Marshal(w.body)
			for _, want := range tc.contains {
				if !strings.Contains(string(body), want) {
					t.Errorf("want %s in %s", want, body)
				}
			}
			for _, unwanted := range tc.absent {
				if strings.Contains(string(body), unwanted) {
					t.Errorf("unexpected %s in %s", unwanted, body)
				}
			}
		})
	}
}

func TestSceneEditorRejectsInvalidWrites(t *testing.T) {
	for _, args := range [][]string{
		{"create", "Evening"},
		{"create", "Evening", "--room", "Office", "--zone", "Office"},
		{"create", " ", "--room", "Office", "--on", "Desk"},
		{"create", "Evening", "--room", "Office"},
		{"create", "Reading", "--room", "Office", "--on", "Desk"},
		{"create", "New", "--from", "Reading", "--room", "Office"},
		{"create", "Test", "--room", "Office", "--on", "outside"},
		{"create", "Test", "--room", "Office", "--temperature", "Strip=3000"},
		{"update", "Reading", "--temperature", "Desk=2000"},
		{"update", "Reading", "--color", "Desk=bad-color"},
		{"update", "Reading", "--color", "Desk=blue", "--temperature", "Desk=3000"},
		{"update", "Reading", "--on", "Desk", "--off", "a"},
		{"update", "Reading", "--brightness", "Desk=0", "--on", "Desk"},
		{"update", "Reading", "--brightness", "Desk=NaN"},
		{"update", "Reading", "--brightness", "Strip=20"},
		{"update", "Reading", "--brightness", "Desk=10", "--brightness", "a=20"},
		{"update", "Reading", "--brightness", "Desk"},
		{"update", "Reading", "--brightness", "Desk="},
		{"update", "Reading", "--brightness", "Desk=200"},
		{"update", "Reading", "--transition", "Desk=NaN"},
		{"update", "Reading", "--transition", "Desk=bad"},
		{"update", "Reading", "--temperature", "Desk=bad"},
		{"update", "Reading", "--color", "Strip=red"},
		{"update", "Reading", "--effect", "Desk=unsupported"},
		{"update", "Reading", "--remove-light", "Strip"},
		{"update", "Reading", "--remove-light", "unknown"},
		{"update", "Reading", "--remove-light", "Desk", "--on", "a"},
		{"update", "Reading"},
		{"update", "Reading", "--palette", "bad-color"},
		{"update", "Reading", "--speed", "NaN"},
		{"update", "Reading", "--name", ""},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			b := sceneBridge{scene: storedScene}
			withClient(t, newFakeClient(t, b.serve))
			if _, err := execute(t, append([]string{"scene"}, args...)...); err == nil || len(b.writes) != 0 {
				t.Fatalf("error %v, writes %+v", err, b.writes)
			}
		})
	}
}

func TestSceneEditorBridgeFeedback(t *testing.T) {
	for _, tc := range []struct {
		name    string
		bridge  sceneBridge
		args    []string
		message string
		writes  int
	}{
		{"partial inventory", sceneBridge{readError: true}, []string{"create", "New", "--room", "Office", "--on", "Desk"}, "partial inventory", 0},
		{"concurrent edit", sceneBridge{changeOnReread: true}, []string{"update", "Reading", "--on", "Desk"}, "changed during the edit", 0},
		{"rejected write", sceneBridge{writeError: true}, []string{"delete", "Reading"}, "rejected scene change", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := tc.bridge
			b.scene = storedScene
			withClient(t, newFakeClient(t, b.serve))
			_, err := execute(t, append([]string{"scene"}, tc.args...)...)
			if err == nil || !strings.Contains(err.Error(), tc.message) || len(b.writes) != tc.writes {
				t.Fatalf("err %v writes %+v", err, b.writes)
			}
		})
	}
}

func TestSceneGetOffersStoredDefinition(t *testing.T) {
	b := sceneBridge{scene: storedScene}
	withClient(t, newFakeClient(t, b.serve))
	out, err := execute(t, "scene", "get", "Reading", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got, want map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(storedScene), &want); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"actions", "palette", "speed", "auto_dynamic"} {
		if !reflect.DeepEqual(got[key], want[key]) {
			t.Errorf("%s = %v, want %v", key, got[key], want[key])
		}
	}
}

func TestCreateUsesExactlyTheRequestedLightSettings(t *testing.T) {
	b := sceneBridge{scene: storedScene}
	withClient(t, newFakeClient(t, b.serve))
	_, err := execute(t, "scene", "create", "New", "--room", "Office", "--on", "Desk", "--on", "Strip", "--brightness", "a=65", "--effect", "Strip=sparkle")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.writes) != 1 {
		t.Fatalf("writes = %+v", b.writes)
	}
	want := []any{
		map[string]any{"target": map[string]any{"rid": "a", "rtype": "light"}, "action": map[string]any{"on": map[string]any{"on": true}, "dimming": map[string]any{"brightness": 65.0}}},
		map[string]any{"target": map[string]any{"rid": "b", "rtype": "light"}, "action": map[string]any{"on": map[string]any{"on": true}, "effects_v2": map[string]any{"action": map[string]any{"effect": "sparkle"}}}},
	}
	if got := b.writes[0].body["actions"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("actions = %#v, want %#v", got, want)
	}
}
