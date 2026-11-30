package cmd

import (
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
}

func hasSceneLightFlags(c *cobra.Command) bool {
	for _, flag := range sceneLightFlags {
		if c.Flags().Changed(flag.name) {
			return true
		}
	}
	return false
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
		rgb, err := hue.ParseColor(value)
		if err != nil {
			return asUsage(err)
		}
		xy := hue.RGBToXY(rgb)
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
}

func parseSceneLightEdits(c *cobra.Command, members []hue.Light) ([]sceneLightEdit, error) {
	var edits []sceneLightEdit
	positions := map[string]int{}
	for _, flag := range sceneLightFlags {
		values, _ := c.Flags().GetStringArray(flag.name)
		seen := map[string]bool{}
		for _, arg := range values {
			target, value := arg, ""
			if flag.name != "on" && flag.name != "off" {
				sep := strings.LastIndexByte(arg, '=')
				if sep <= 0 || sep == len(arg)-1 {
					return nil, usagef("--%s expects LIGHT=VALUE, got %s", flag.name, strconv.Quote(arg))
				}
				target, value = arg[:sep], arg[sep+1:]
			}
			light, err := hue.FindSceneLight(members, target)
			if err != nil {
				return nil, err
			}
			if seen[light.ID] {
				return nil, usagef("--%s specified twice for %q", flag.name, target)
			}
			seen[light.ID] = true
			pos, ok := positions[light.ID]
			if !ok {
				pos = len(edits)
				positions[light.ID] = pos
				edits = append(edits, sceneLightEdit{light: light})
			}
			if err := setSceneLightValue(&edits[pos].settings, flag.name, value); err != nil {
				return nil, err
			}
		}
	}
	return edits, nil
}

func sceneActionIndex(actions []hue.SceneLightAction, id string) int {
	return slices.IndexFunc(actions, func(action hue.SceneLightAction) bool {
		return action.Target.RID == id && action.Target.RType == hue.ResourceTypeLight
	})
}

func sceneActions(c *cobra.Command, client *hue.Client, scene hue.Scene) ([]hue.SceneLightAction, error) {
	members, err := client.SceneGroupLights(c.Context(), scene.Group)
	if err != nil {
		return nil, err
	}
	edits, err := parseSceneLightEdits(c, members)
	if err != nil {
		return nil, err
	}
	actions := slices.Clone(scene.Actions)
	if capture, _ := c.Flags().GetBool("capture"); capture {
		if len(members) == 0 {
			return nil, usagef("selected group contains no lights")
		}
		actions = make([]hue.SceneLightAction, 0, len(members))
		for _, light := range members {
			actions = append(actions, light.SnapshotAction())
		}
	}
	for _, edit := range edits {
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
			return nil, asUsage(err)
		}
		actions[pos].Action = action
	}
	remove, _ := c.Flags().GetStringArray("remove-light")
	for _, target := range remove {
		light, err := hue.FindSceneLight(members, target)
		// Old scenes may still refer to a removed light by ID.
		id := target
		if err == nil {
			id = light.ID
		}
		pos := sceneActionIndex(actions, id)
		if pos < 0 {
			if err != nil {
				return nil, err
			}
			return nil, usagef("scene has no action for %q", target)
		}
		if slices.ContainsFunc(edits, func(edit sceneLightEdit) bool { return edit.light.ID == id }) {
			return nil, usagef("cannot edit and remove %q in one update", target)
		}
		actions = slices.Delete(actions, pos, pos+1)
	}
	return actions, nil
}
