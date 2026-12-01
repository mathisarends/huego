package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/mathisarends/huego/internal/hue"
	"github.com/spf13/cobra"
)

var sceneLightFlags = []struct{ name, help string }{
	{"on", "LIGHT to turn on"},
	{"off", "LIGHT to turn off"},
	{"brightness", "LIGHT=PERCENT (0–100)"},
	{"temperature", "LIGHT=KELVIN"},
	{"color", "LIGHT=COLOR (color name or hex)"},
	{"effect", "LIGHT=EFFECT (name or none)"},
	{"transition", "LIGHT=SECONDS to fade"},
}

func addSceneLightFlags(c *cobra.Command) {
	for _, flag := range sceneLightFlags {
		c.Flags().StringArray(flag.name, nil, flag.help+" (repeatable)")
	}
	c.Flags().Bool("capture", false, "use the current state of every group light as the starting point")
	c.Flags().String("actions", "", "CLIP action array as JSON, or - to read an array from stdin")
	c.Flags().Bool("replace-actions", false, "replace the complete action array supplied by --actions")
	c.MarkFlagsMutuallyExclusive("actions", "capture")
	for _, flag := range sceneLightFlags {
		c.MarkFlagsMutuallyExclusive("actions", flag.name)
	}
}

type sceneLightChange struct {
	target, flag, value string
}

type sceneActionInput struct {
	changes []sceneLightChange
	actions []hue.SceneLightAction
	remove  []string
	capture bool
	replace bool
}

func (in sceneActionInput) changed() bool {
	return in.capture || in.actions != nil || len(in.changes) > 0 || len(in.remove) > 0
}

func readSceneActionInput(c *cobra.Command) (sceneActionInput, error) {
	var in sceneActionInput
	var err error
	in.capture, _ = c.Flags().GetBool("capture")
	in.replace, _ = c.Flags().GetBool("replace-actions")
	in.remove, _ = c.Flags().GetStringArray("remove-light")
	for _, target := range in.remove {
		if strings.TrimSpace(target) == "" {
			return in, usagef("--remove-light requires a light name or ID")
		}
	}
	if in.replace && !c.Flags().Changed("actions") {
		return in, usagef("--replace-actions requires --actions")
	}
	if c.Flags().Changed("actions") {
		arg, _ := c.Flags().GetString("actions")
		reader := io.Reader(strings.NewReader(arg))
		if arg == "-" {
			reader = c.InOrStdin()
		}
		decoder := json.NewDecoder(reader)
		if err := decoder.Decode(&in.actions); err != nil || in.actions == nil {
			return in, usagef("--actions expects a JSON array")
		}
		if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
			return in, usagef("--actions expects one JSON array")
		}
		if len(in.actions) == 0 && !in.replace {
			return in, usagef("an empty action array requires --replace-actions")
		}
		targets := make(map[string]bool, len(in.actions))
		for _, action := range in.actions {
			if action.Target.RType != hue.ResourceTypeLight || strings.TrimSpace(action.Target.RID) == "" || len(action.Action) == 0 {
				return in, usagef("each action requires a light target with rid and rtype, and a nonempty action object")
			}
			target := strings.ToLower(strings.TrimSpace(action.Target.RID))
			if targets[target] {
				return in, usagef("duplicate action for light %q", action.Target.RID)
			}
			targets[target] = true
		}
	}
	in.changes, err = readSceneLightChanges(c)
	if err != nil {
		return in, err
	}
	_, err = parseSceneLightEdits(in.changes, nil)
	return in, err
}

func setSceneLightValue(s *hue.SceneLightSettings, flag, value string) error {
	switch flag {
	case "on", "off":
		if s.On != nil {
			return usagef("specify only one power setting per light")
		}
		on := flag == "on"
		s.On = &on
	case "brightness":
		v, err := parsePercentage(value, "brightness")
		if err != nil {
			return asUsage(err)
		}
		if math.IsNaN(v) {
			return usagef("brightness must be a finite percentage")
		}
		s.Brightness = &v
	case "transition":
		v, err := parseFloat(value, "transition")
		if err != nil {
			return asUsage(err)
		}
		if !(v >= 0 && v <= math.MaxInt32/1000.0) {
			return usagef("invalid transition duration")
		}
		s.Transition = &v
	case "temperature":
		k, err := parseKelvin(value)
		if err != nil {
			return asUsage(err)
		}
		s.Kelvin = &k
	case "color":
		xy, err := hue.ParseColorXY(value)
		if err != nil {
			return asUsage(err)
		}
		s.Color = &xy
	case "effect":
		s.Effect = hue.NormalizeEffect(value)
		if s.Effect == "" {
			return usagef("--effect requires a name or none")
		}
	}
	return nil
}

type sceneLightEdit struct {
	light    hue.Light
	settings hue.SceneLightSettings
	seen     map[string]bool
}

func readSceneLightChanges(c *cobra.Command) ([]sceneLightChange, error) {
	var changes []sceneLightChange
	for _, flag := range sceneLightFlags {
		values, _ := c.Flags().GetStringArray(flag.name)
		for _, arg := range values {
			target, value := arg, ""
			if flag.name != "on" && flag.name != "off" {
				sep := strings.LastIndexByte(arg, '=')
				if sep <= 0 || sep == len(arg)-1 {
					return nil, usagef("--%s expects LIGHT=VALUE, got %s", flag.name, strconv.Quote(arg))
				}
				target, value = arg[:sep], arg[sep+1:]
			}
			if strings.TrimSpace(target) == "" {
				return nil, usagef("--%s requires a light name or ID", flag.name)
			}
			changes = append(changes, sceneLightChange{target: target, flag: flag.name, value: value})
		}
	}
	return changes, nil
}

func parseSceneLightEdits(changes []sceneLightChange, resolve func(string) (hue.Light, error)) ([]sceneLightEdit, error) {
	var edits []sceneLightEdit
	positions := map[string]int{}
	for _, change := range changes {
		light := hue.Light{ID: strings.ToLower(strings.TrimSpace(change.target))}
		if resolve != nil {
			var err error
			light, err = resolve(change.target)
			if err != nil {
				return nil, err
			}
		}
		pos, ok := positions[light.ID]
		if !ok {
			pos = len(edits)
			positions[light.ID] = pos
			edits = append(edits, sceneLightEdit{light: light, seen: map[string]bool{}})
		}
		edit := &edits[pos]
		if edit.seen[change.flag] {
			return nil, usagef("--%s specified twice for %q", change.flag, change.target)
		}
		edit.seen[change.flag] = true
		if err := setSceneLightValue(&edit.settings, change.flag, change.value); err != nil {
			return nil, err
		}
	}
	for _, edit := range edits {
		if _, err := edit.settings.LightingUpdate(edit.settings.Effect); err != nil {
			return nil, asUsage(err)
		}
	}
	return edits, nil
}

func sceneActionIndex(actions []hue.SceneLightAction, id string) int {
	return slices.IndexFunc(actions, func(action hue.SceneLightAction) bool {
		return action.Target.RID == id && action.Target.RType == hue.ResourceTypeLight
	})
}

func sceneActions(c *cobra.Command, client *hue.Client, scene hue.Scene, in sceneActionInput) ([]hue.SceneLightAction, error) {
	var members []hue.Light
	if in.capture || len(in.actions) > 0 || len(in.changes) > 0 ||
		slices.ContainsFunc(in.remove, func(target string) bool { return sceneActionIndex(scene.Actions, target) < 0 }) {
		var err error
		members, err = client.SceneGroupLights(c.Context(), scene.Group)
		if err != nil {
			return nil, err
		}
	}
	edits, err := parseSceneLightEdits(in.changes, func(target string) (hue.Light, error) {
		return hue.FindSceneLight(members, target)
	})
	if err != nil {
		return nil, err
	}
	actions := slices.Clone(scene.Actions)
	if in.replace {
		actions = make([]hue.SceneLightAction, 0, len(in.actions))
	}
	if in.capture {
		if len(members) == 0 {
			return nil, usagef("selected group contains no lights")
		}
		actions = make([]hue.SceneLightAction, 0, len(members))
		for _, light := range members {
			actions = append(actions, light.SnapshotAction())
		}
	}
	edited := map[string]bool{}
	for _, input := range in.actions {
		light, err := hue.FindSceneLight(members, input.Target.RID)
		if err == nil {
			input.Target.RID = light.ID
		} else {
			var missing *hue.ResourceNotFoundError
			if !errors.As(err, &missing) || sceneActionIndex(scene.Actions, input.Target.RID) < 0 {
				return nil, err
			}
		}
		id := input.Target.RID
		if edited[id] {
			return nil, usagef("duplicate action for light %q", id)
		}
		edited[id] = true
		if pos := sceneActionIndex(actions, id); pos >= 0 {
			actions[pos].Action = mergeSceneAction(actions[pos].Action, input.Action)
		} else {
			actions = append(actions, input)
		}
	}
	for _, edit := range edits {
		edited[edit.light.ID] = true
		pos := sceneActionIndex(actions, edit.light.ID)
		if pos < 0 {
			pos = len(actions)
			actions = append(actions, hue.SceneLightAction{Target: hue.ResourceReference{RID: edit.light.ID, RType: hue.ResourceTypeLight}})
		}
		action := maps.Clone(actions[pos].Action)
		if action == nil {
			action = map[string]any{}
		}
		if err := edit.settings.Apply(edit.light, action); err != nil {
			return nil, err
		}
		actions[pos].Action = action
	}
	for _, target := range in.remove {
		id := target
		pos := sceneActionIndex(actions, id)
		if pos < 0 {
			light, err := hue.FindSceneLight(members, target)
			if err != nil {
				return nil, err
			}
			id = light.ID
			pos = sceneActionIndex(actions, id)
		}
		if pos < 0 {
			return nil, &hue.ResourceNotFoundError{Message: fmt.Sprintf("scene has no action for %q", target)}
		}
		if edited[id] {
			return nil, &targetError{code: "conflict", targetID: id, message: fmt.Sprintf("cannot edit and remove %q in one update", target)}
		}
		actions = slices.Delete(actions, pos, pos+1)
	}
	return actions, nil
}

func mergeSceneAction(current, patch map[string]any) map[string]any {
	merged := make(map[string]any, len(current)+len(patch))
	maps.Copy(merged, current)
	for key, value := range patch {
		before, beforeOK := current[key].(map[string]any)
		after, afterOK := value.(map[string]any)
		if beforeOK && afterOK {
			value = mergeSceneAction(before, after)
		}
		merged[key] = value
	}
	return merged
}
