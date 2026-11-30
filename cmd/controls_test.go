package cmd

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mathisarends/huego/internal/hue"
)

const (
	homeID         = "11111111-1111-1111-1111-111111111111"
	homeGroupedID  = "22222222-2222-2222-2222-222222222222"
	effectLightID  = "33333333-3333-3333-3333-333333333333"
	plainLightID   = "44444444-4444-4444-4444-444444444444"
	updatedPayload = `{"data":[{"rid":"x","rtype":"light"}],"errors":[]}`
)

// recordingBridge serves fixed GET responses by path and records PUT bodies.
type recordingBridge struct {
	t     *testing.T
	gets  map[string]any
	puts  map[string]hue.LightUpdate
	order []string
}

func newRecordingBridge(t *testing.T, gets map[string]any) *recordingBridge {
	return &recordingBridge{t: t, gets: gets, puts: map[string]hue.LightUpdate{}}
}

func (b *recordingBridge) handle(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/clip/v2/resource/")
	b.order = append(b.order, r.Method+" "+path)
	switch r.Method {
	case http.MethodGet:
		body, ok := b.gets[path]
		if !ok {
			b.t.Fatalf("unexpected GET %s", path)
		}
		writeJSONFixture(b.t, w, body)
	case http.MethodPut:
		var update hue.LightUpdate
		decodeJSONFixture(b.t, r, &update)
		b.puts[path] = update
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(updatedPayload))
	default:
		b.t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
	}
}

func (b *recordingBridge) use(t *testing.T) {
	withClient(t, newFakeClient(t, b.handle))
}

func homeGets() map[string]any {
	return map[string]any{
		"bridge_home": hue.APIResponse[hue.Group]{Data: []hue.Group{{
			ID:       homeID,
			Type:     hue.ResourceTypeBridgeHome,
			Services: []hue.ResourceReference{{RID: homeGroupedID, RType: hue.ResourceTypeGroupedLight}},
		}}},
		"grouped_light": hue.APIResponse[hue.GroupedLight]{Data: []hue.GroupedLight{{
			ID: homeGroupedID, On: &hue.OnState{On: true}, Dimming: &hue.DimmingState{Brightness: 40},
		}}},
		"light": hue.APIResponse[hue.Light]{Data: []hue.Light{
			{ID: plainLightID, Metadata: hue.NamedMetadata{Name: "Desk"}, On: hue.OnState{On: true}},
		}},
	}
}

func TestHomeOffSwitchesBridgeHomeGroupedLight(t *testing.T) {
	bridge := newRecordingBridge(t, homeGets())
	bridge.use(t)

	if _, err := execute(t, "home", "update", "--off", "-t", "2"); err != nil {
		t.Fatalf("execute() error = %v", err)
	}
	update, ok := bridge.puts["grouped_light/"+homeGroupedID]
	if !ok {
		t.Fatalf("no PUT to the home grouped_light; requests: %v", bridge.order)
	}
	if update.On == nil || update.On.On {
		t.Fatalf("On = %+v, want off", update.On)
	}
	if update.Dynamics == nil || update.Dynamics.Duration == nil || *update.Dynamics.Duration != 2000 {
		t.Fatalf("Dynamics = %+v, want 2000ms fade", update.Dynamics)
	}
}

func TestHomeRejectsTargetArgument(t *testing.T) {
	newRecordingBridge(t, homeGets()).use(t)

	if _, err := execute(t, "home", "update", "--on", "Kitchen"); err == nil {
		t.Fatal("execute() error = nil, want an argument count error")
	}
}

func TestHomeGetShowsAggregateState(t *testing.T) {
	newRecordingBridge(t, homeGets()).use(t)

	out, err := execute(t, "home", "get")
	if err != nil {
		t.Fatalf("execute() error = %v", err)
	}
	for _, want := range []string{"Home", "on", "40%", "Desk"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, want it to contain %q", out, want)
		}
	}
}

func TestDimAndBrightenSendRelativeSteps(t *testing.T) {
	tests := []struct {
		args       []string
		wantAction hue.DimmingDeltaAction
		wantDelta  float64
		wantOn     bool
	}{
		{[]string{"home", "update", "--brightness-delta", "-10"}, hue.DimmingDeltaDown, 10, false},
		{[]string{"home", "update", "--brightness-delta", "-25"}, hue.DimmingDeltaDown, 25, false},
		{[]string{"home", "update", "--brightness-delta", "10"}, hue.DimmingDeltaUp, 10, true},
		{[]string{"home", "update", "--brightness-delta", "5"}, hue.DimmingDeltaUp, 5, true},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			bridge := newRecordingBridge(t, homeGets())
			bridge.use(t)

			if _, err := execute(t, tt.args...); err != nil {
				t.Fatalf("execute() error = %v", err)
			}
			update := bridge.puts["grouped_light/"+homeGroupedID]
			if update.DimmingDelta == nil || update.DimmingDelta.Action != tt.wantAction || update.DimmingDelta.BrightnessDelta != tt.wantDelta {
				t.Fatalf("DimmingDelta = %+v, want %s by %v", update.DimmingDelta, tt.wantAction, tt.wantDelta)
			}
			if gotOn := update.On != nil && update.On.On; gotOn != tt.wantOn {
				t.Fatalf("turns on = %v, want %v", gotOn, tt.wantOn)
			}
		})
	}
}

func TestControlInputIsValidatedBeforeAnyRequest(t *testing.T) {
	tests := [][]string{
		{"home", "update"},
		{"home", "update", "--on", "--off"},
		{"home", "update", "--off", "--toggle"},
		{"home", "update", "--on", "--brightness", "0"},
		{"home", "update", "--transition", "1"},
		{"home", "update", "--brightness", "NaN"},
		{"home", "update", "--brightness", "50", "--brightness-delta", "-20"},
		{"home", "update", "--temperature", "2700", "--color", "red"},
		{"home", "update", "--effect", "fire"},
		{"light", "update", "Desk", "--effect", ""},
		{"light", "update", "Desk", "--effect", "fire", "--color", "red"},
		{"sensor", "update", "Desk"},
		{"automation", "update", "Timer", "--enabled", "maybe"},
		{"smart-scene", "update", "Office/Day"},
		{"home", "update", "--brightness-delta", "0"},
		{"home", "update", "--brightness-delta", "-150"},
		{"home", "update", "--brightness", "abc"},
		{"home", "update", "--color", "not-a-color"},
		{"home", "update", "--temperature", "100"},
		{"home", "update", "--on", "--transition", "-1"},
		{"home", "update", "--on", "--brightness", "101"},
	}
	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			bridge := newRecordingBridge(t, homeGets())
			bridge.use(t)

			_, err := execute(t, args...)
			if err == nil {
				t.Fatal("expected a validation error")
			}
			if _, code := classifyError(err); code != exitUsage {
				t.Fatalf("error %v classified as %d, want usage", err, code)
			}
			if len(bridge.order) != 0 {
				t.Fatalf("requests = %v, want none", bridge.order)
			}
		})
	}
}

func effectGets() map[string]any {
	return map[string]any{
		"light": hue.APIResponse[hue.Light]{Data: []hue.Light{{
			ID: effectLightID, Metadata: hue.NamedMetadata{Name: "Candle"},
			Effects: &hue.EffectsState{Status: hue.EffectNone, EffectValues: []string{hue.EffectNone, "candle", "fire"}},
		}}},
		"light/" + effectLightID: hue.APIResponse[hue.Light]{Data: []hue.Light{{
			ID: effectLightID, Metadata: hue.NamedMetadata{Name: "Candle"},
			Effects: &hue.EffectsState{Status: hue.EffectNone, EffectValues: []string{hue.EffectNone, "candle", "fire"}},
		}}},
	}
}

func TestLightEffect(t *testing.T) {
	tests := []struct {
		effect string
		want   string
	}{
		{"fire", "fire"},
		{"none", hue.EffectNone},
	}
	for _, tt := range tests {
		t.Run(tt.effect, func(t *testing.T) {
			bridge := newRecordingBridge(t, effectGets())
			bridge.use(t)

			if _, err := execute(t, "light", "update", "Candle", "--effect", tt.effect); err != nil {
				t.Fatalf("execute() error = %v", err)
			}
			update := bridge.puts["light/"+effectLightID]
			if update.Effects == nil || update.Effects.Effect != tt.want {
				t.Fatalf("Effects = %+v, want effect %q", update.Effects, tt.want)
			}
		})
	}
}

func TestLightEffectRejectsUnsupportedEffect(t *testing.T) {
	bridge := newRecordingBridge(t, effectGets())
	bridge.use(t)

	_, err := execute(t, "light", "update", "Candle", "--effect", "sparkle")
	if err == nil || !strings.Contains(err.Error(), "candle, fire") {
		t.Fatalf("error = %v, want it to list the supported effects", err)
	}
	if len(bridge.puts) != 0 {
		t.Fatalf("puts = %v, want none", bridge.puts)
	}
}

func TestLightUpdateCombinesSettingsInOneWrite(t *testing.T) {
	b := newRecordingBridge(t, nil)
	b.use(t)
	_, err := execute(t, "light", "update", plainLightID, "--color", "gold", "--brightness", "42", "--transition", "1.5")
	if err != nil {
		t.Fatal(err)
	}
	path := "light/" + plainLightID
	if len(b.order) != 1 || b.order[0] != "PUT "+path {
		t.Fatalf("requests = %v, want one PUT", b.order)
	}
	p := b.puts[path]
	if p.On == nil || !p.On.On || p.Color == nil || p.Color.XY == nil || p.Dimming == nil || p.Dimming.Brightness != 42 || p.Dynamics == nil || p.Dynamics.Duration == nil || *p.Dynamics.Duration != 1500 {
		t.Fatalf("unexpected combined update: %+v", p)
	}
}

func TestModernEffectAcrossLightCommands(t *testing.T) {
	light := `{"id":"` + effectLightID + `","metadata":{"name":"Strip"},"effects":{"effect_values":["candle","fire"]},"effects_v2":{"action":{"effect_values":["sparkle","candle","no_effect"]},"status":{"effect":"sparkle"}}}`
	data := `{"data":[` + light + `]}`
	var puts []string
	newRoutedBridge(t, map[string]string{"/light": data, "/light/" + effectLightID: data, "/room": `{"data":[]}`}, &puts)
	out, err := execute(t, "light", "get", effectLightID, "--json")
	var v lightView
	if err != nil || json.Unmarshal([]byte(out), &v) != nil || v.Effect != "sparkle" || strings.Join(v.Capabilities.Effects, ",") != "candle,fire,sparkle" {
		t.Fatalf("get: %s, %v", out, err)
	}
	out, err = execute(t, "__complete", "light", "update", effectLightID, "--effect", "")
	if err != nil || !strings.Contains(out, "sparkle\n") {
		t.Fatalf("complete: %s, %v", out, err)
	}
	for _, tc := range []struct{ effect, body string }{
		{"SPARKLE", `{"effects_v2":{"action":{"effect":"sparkle"}}}`},
		{"none", `{"effects_v2":{"action":{"effect":"no_effect"}}}`},
		{"fire", `{"effects":{"effect":"fire"}}`},
	} {
		puts = nil
		_, err := execute(t, "light", "update", effectLightID, "--effect", tc.effect)
		if err != nil || len(puts) != 1 || puts[0] != "/light/"+effectLightID+" "+tc.body {
			t.Errorf("%s: writes %v, err %v", tc.effect, puts, err)
		}
	}
}
