package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mathisarends/huego/internal/hue"
)

func TestExplicitPowerForEveryLightTarget(t *testing.T) {
	for _, kind := range []string{"light", "room", "zone", "home"} {
		t.Run(kind, func(t *testing.T) {
			bridge := newRecordingBridge(t, homeGets())
			bridge.gets[kind+"/"+homeID] = bridge.gets["bridge_home"]
			bridge.use(t)
			args := []string{kind, "update"}
			path := "grouped_light/" + homeGroupedID
			if kind != "home" {
				args = append(args, homeID)
			}
			if kind == "light" {
				path = "light/" + homeID
			}
			for _, setting := range [][]string{{"--brightness", "30"}, {"--color", "#400000"}, {"--temperature", "3000"}, {"--brightness-delta", "15"}} {
				for _, power := range []string{"", "--on=true", "--on=false", "--off"} {
					flags := slices.Clone(setting)
					if power != "" {
						flags = append(flags, power)
					}
					if _, err := execute(t, append(slices.Clone(args), flags...)...); err != nil {
						t.Fatalf("%v: %v", flags, err)
					}
					on := bridge.puts[path].On
					if on == nil || on.On != (power != "--on=false" && power != "--off") {
						t.Fatalf("%v: power %+v", flags, on)
					}
				}
			}
			for _, power := range []string{"--on", "--on=false", "--off"} {
				if _, err := execute(t, append(slices.Clone(args), power)...); err != nil {
					t.Fatalf("%s: %v", power, err)
				}
				if on := bridge.puts[path].On; on == nil || on.On != (power == "--on") {
					t.Fatalf("%s: power %+v", power, on)
				}
			}
			before := len(bridge.order)
			for _, flags := range [][]string{{"--on=false", "--toggle"}, {"--on=false", "--off"}, {"--on", "-b", "0"}} {
				_, err := execute(t, append(slices.Clone(args), flags...)...)
				if err == nil || len(bridge.order) != before {
					t.Fatalf("%v: err=%v requests=%v", flags, err, bridge.order[before:])
				}
			}
		})
	}
}

func TestSceneSelectorsRejectLiteralAndQualifiedCollisions(t *testing.T) {
	const literalID = "eeeeeeee-0000-0000-0000-000000000001"
	const zoneSceneID = "eeeeeeee-0000-0000-0000-000000000002"
	items := `{"data":[
		{"id":"` + officeSmartID + `","metadata":{"name":"Relax"},"group":{"rid":"` + officeRoomID + `","rtype":"room"}},
		{"id":"` + zoneSceneID + `","metadata":{"name":"Relax"},"group":{"rid":"z","rtype":"zone"}},
		{"id":"` + literalID + `","metadata":{"name":"Office/Relax"},"group":{"rid":"` + kitchenRoomID + `","rtype":"room"}}]}`
	withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("ambiguous request wrote %s %s", r.Method, r.URL.Path)
		}
		switch strings.TrimPrefix(r.URL.Path, "/clip/v2/resource/") {
		case "scene", "smart_scene":
			_, _ = io.WriteString(w, items)
		case "room":
			_, _ = io.WriteString(w, smartSceneGets["/room"])
		case "zone":
			_, _ = io.WriteString(w, `{"data":[{"id":"z","metadata":{"name":"Office"}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	for _, args := range [][]string{
		{"scene", "get", "Office/Relax"},
		{"scene", "activate", "Office/Relax"},
		{"scene", "update", "Office/Relax", "--speed", "0.5"},
		{"scene", "delete", "Office/Relax"},
		{"smart-scene", "get", "Office/Relax"},
		{"smart-scene", "update", "Office/Relax", "--active", "true"},
	} {
		_, err := execute(t, args...)
		if err == nil {
			t.Fatalf("%v succeeded with an ambiguous scene", args)
		}
		report, exit := classifyError(err)
		if exit != exitNotFound || report.Code != "ambiguous" ||
			!slices.Equal(report.Candidates, []string{officeSmartID, literalID, zoneSceneID}) {
			t.Fatalf("%v: report=%+v exit=%d", args, report, exit)
		}
		if len(report.Matches) != 3 || report.Matches[0].Display != report.Matches[2].Display ||
			report.Matches[0].Group.RType == report.Matches[2].Group.RType {
			t.Fatalf("%v: matches=%+v", args, report.Matches)
		}
	}
	out, err := execute(t, "scene", "list", "--group", officeRoomID, "--names")
	if err != nil || strings.TrimSpace(out) != officeSmartID {
		t.Fatalf("picker: out=%q err=%v", out, err)
	}
}

func TestGroupWriteReceiptRoundTripsLogicalID(t *testing.T) {
	for _, kind := range []string{"room", "zone"} {
		t.Run(kind, func(t *testing.T) {
			fixture := fmt.Sprintf(`{"data":[{"id":%q,"metadata":{"name":"Office"},"services":[{"rid":%q,"rtype":"grouped_light"}]}]}`, homeID, homeGroupedID)
			var requests []string
			serve := func(w http.ResponseWriter, r *http.Request) {
				path := strings.TrimPrefix(r.URL.Path, "/clip/v2/resource/")
				requests = append(requests, r.Method+" "+path)
				switch path {
				case kind, kind + "/" + homeID:
					_, _ = io.WriteString(w, fixture)
				case "grouped_light", "light":
					_, _ = io.WriteString(w, `{"data":[]}`)
				case "grouped_light/" + homeGroupedID:
					_, _ = fmt.Fprintf(w, `{"data":[{"rid":%q,"rtype":"grouped_light"}]}`, homeGroupedID)
				default:
					http.NotFound(w, r)
				}
			}
			withClient(t, newFakeClient(t, serve))
			out, err := execute(t, kind, "list", "--json")
			var groups []groupView
			if err != nil || json.Unmarshal([]byte(out), &groups) != nil || len(groups) != 1 {
				t.Fatalf("list: %s %v", out, err)
			}
			requests = nil
			withClient(t, newFakeClient(t, serve))
			out, err = execute(t, kind, "update", groups[0].ID, "--off", "--json")
			var receipt struct {
				Target   serviceRef
				Affected []serviceRef
			}
			if err != nil || json.Unmarshal([]byte(out), &receipt) != nil || receipt.Target != (serviceRef{ID: homeID, Type: kind}) ||
				!slices.Equal(receipt.Affected, []serviceRef{{ID: homeGroupedID, Type: "grouped_light"}}) ||
				!slices.Equal(requests, []string{"GET " + kind + "/" + homeID, "PUT grouped_light/" + homeGroupedID}) {
				t.Fatalf("update: %s %v requests=%v", out, err, requests)
			}
			if out, err := execute(t, kind, "get", receipt.Target.ID, "--json"); err != nil || !strings.Contains(out, homeID) {
				t.Fatalf("get: %s %v", out, err)
			}
		})
	}
}

func TestUnknownGroupedPowerAndContactAreNotFalseObservations(t *testing.T) {
	gets := map[string]string{
		"/room":            `{"data":[{"id":"r","metadata":{"name":"Office"},"services":[{"rid":"g","rtype":"grouped_light"}]}]}`,
		"/light":           `{"data":[]}`,
		"/grouped_light":   `{"data":[{"id":"g","on":{}}]}`,
		"/grouped_light/g": `{"data":[{"id":"g","on":{}}]}`,
	}
	var puts []string
	newRoutedBridge(t, gets, &puts)
	out, err := execute(t, "room", "get", "Office", "--json")
	if err != nil || !strings.Contains(out, `"on":null`) {
		t.Fatalf("get: %s %v", out, err)
	}
	_, err = execute(t, "room", "update", "Office", "--toggle")
	if err == nil || len(puts) != 0 {
		t.Fatalf("toggle: %v, writes: %v", err, puts)
	}
	if report, _ := classifyError(err); report.Code != "state_unknown" {
		t.Fatalf("toggle report: %+v", report)
	}
	for state, want := range map[string]string{"": "unknown", "future": "unknown", "contact": "closed", "no_contact": "open"} {
		var sensor hue.Sensor
		if err := json.Unmarshal([]byte(fmt.Sprintf(`{"type":"contact","contact_report":{"state":%q}}`, state)), &sensor); err != nil {
			t.Fatal(err)
		}
		if reading, ok := sensor.Reading(); !ok || reading.Value != want {
			t.Errorf("%q: reading=%+v present=%v", state, reading, ok)
		}
	}
}

func TestTargetedReadsAndPickersUseExpectedRequests(t *testing.T) {
	cases := []struct {
		args, requests []string
	}{
		{[]string{"light", "get", "Desk Lamp"}, []string{"light", "room"}},
		{[]string{"light", "get", deskLampID}, []string{"light/" + deskLampID, "room"}},
		{[]string{"scene", "get", sceneEditID}, []string{"scene/" + sceneEditID, "room/g"}},
		{[]string{"scene", "get", "Reading"}, []string{"scene", "room/g"}},
		{[]string{"home", "get"}, []string{"bridge_home", "grouped_light", "light"}},
		{[]string{"device", "list", "--names"}, []string{"device"}},
		{[]string{"light", "list", "--names"}, []string{"light"}},
		{[]string{"room", "list", "--names"}, []string{"room"}},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			var got []string
			withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
				path := strings.TrimPrefix(r.URL.Path, "/clip/v2/resource/")
				got = append(got, path)
				switch path {
				case "scene", "scene/" + sceneEditID:
					_, _ = io.WriteString(w, `{"data":[`+storedScene+`]}`)
				case "room/g":
					_, _ = io.WriteString(w, `{"data":[`+sceneEditGroup+`]}`)
				case "device":
					_, _ = io.WriteString(w, `{"data":[{"id":"d","metadata":{"name":"Bridge"}}]}`)
				case "bridge_home":
					writeJSONFixture(t, w, homeGets()["bridge_home"])
				default:
					homeFixture(t)(w, r)
				}
			}))
			if out, err := execute(t, tc.args...); err != nil || out == "" || !slices.Equal(got, tc.requests) {
				t.Fatalf("out=%q err=%v requests=%v, want %v", out, err, got, tc.requests)
			}
		})
	}
}

func TestPickerAndCompletionUseIDsForDuplicatesAndStoredLights(t *testing.T) {
	lights := fmt.Sprintf(`{"data":[{"id":%q,"metadata":{"name":"Desk Lamp"}},{"id":%q,"metadata":{"name":"desk lamp"}}]}`, deskLampID, plainLightID)
	withClient(t, newFakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/clip/v2/resource/") {
		case "light":
			_, _ = io.WriteString(w, lights)
		case "scene", "scene/" + sceneEditID:
			_, _ = io.WriteString(w, `{"data":[`+storedScene+`]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	for _, args := range [][]string{{"light", "list", "--names"}, {"__complete", "light", "update", ""}} {
		out, err := execute(t, args...)
		if err != nil || !strings.Contains(out, deskLampID+"\n") || !strings.Contains(out, plainLightID+"\n") {
			t.Fatalf("%v: %q %v", args, out, err)
		}
	}
	out, err := execute(t, "__complete", "scene", "update", "Reading", "--remove-light", "")
	if err != nil || !strings.HasPrefix(out, "a\nretired\n") || strings.Contains(out, deskLampID) {
		t.Fatalf("remove-light completion: %q %v", out, err)
	}
}

func TestCapabilitiesDistinguishUnknownRangeAndScheduleState(t *testing.T) {
	newRoutedBridge(t, map[string]string{
		"/light/" + deskLampID:           `{"data":[{"id":"` + deskLampID + `","color_temperature":{}}]}`,
		"/smart_scene/" + kitchenSmartID: `{"data":[{"id":"` + kitchenSmartID + `","state":"inactive"}]}`,
		"/smart_scene/" + officeSmartID:  `{"data":[{"id":"` + officeSmartID + `","state":"new_firmware_state"}]}`,
		"/room":                          `{"data":[]}`,
	}, nil)
	out, err := execute(t, "light", "get", deskLampID, "--json")
	if err != nil || !strings.Contains(out, `"temperature":true`) || strings.Contains(out, `"temperature_kelvin"`) {
		t.Fatalf("light: %q %v", out, err)
	}
	for id, expected := range map[string]string{kitchenSmartID: `"active":false`, officeSmartID: `"active":null`} {
		out, err := execute(t, "smart-scene", "get", id, "--json")
		if err != nil || !strings.Contains(out, expected) {
			t.Fatalf("smart scene %s: %q %v", id, out, err)
		}
	}
}
