package cmd

import (
	"encoding/json"
	"errors"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mathisarends/huego/internal/hue"
	"github.com/spf13/cobra"
)

func validSceneName(name string) error {
	if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 32 {
		return usagef("scene name must be 1–32 characters")
	}
	return nil
}

func addSceneLightFlags(c *cobra.Command) {
	f := c.Flags()
	f.Bool("on", false, "switch on at recall")
	f.Bool("off", false, "switch off at recall")
	c.MarkFlagsMutuallyExclusive("on", "off")
	addBrightnessFlag(c)
	addTransitionFlag(c)
	f.String("color", "", "color name or hex value")
	f.Int("temperature", 0, "color temperature in kelvin")
	c.MarkFlagsMutuallyExclusive("color", "temperature")
	f.String("effect", "", "effect name or none")
}

func sceneLightSettings(c *cobra.Command) (s hue.SceneLightSettings, err error) {
	f := c.Flags()
	s.Brightness, s.Transition, err = brightnessAndTransitionFlags(c)
	if err != nil {
		return
	}
	if s.Brightness != nil && math.IsNaN(*s.Brightness) || s.Transition != nil && (math.IsNaN(*s.Transition) || math.IsInf(*s.Transition, 0) || *s.Transition > math.MaxInt32/1000.0) {
		return s, usagef("invalid brightness or transition")
	}
	if f.Changed("on") || f.Changed("off") {
		on, _ := f.GetBool("on")
		if f.Changed("off") {
			off, _ := f.GetBool("off")
			on = !off
		}
		s.On = &on
	}
	if f.Changed("temperature") {
		k, _ := f.GetInt("temperature")
		s.Kelvin = &k
	}
	if f.Changed("color") {
		value, _ := f.GetString("color")
		rgb, e := hue.ParseColor(value)
		if e != nil {
			return s, asUsage(e)
		}
		xy := hue.RGBToXY(rgb)
		s.Color = &xy
	}
	s.Effect, _ = f.GetString("effect")
	if s.Effect == "none" {
		s.Effect = hue.EffectNone
	}
	return s, nil
}

func addScenePlaybackFlags(c *cobra.Command) {
	c.Flags().Float64("speed", 0, "dynamic palette speed (0–1)")
	c.Flags().Bool("auto-dynamic", false, "start the palette on normal activation")
	c.Flags().StringSlice("palette", nil, "replace the palette with up to nine comma-separated color names or hex values")
}

func scenePlayback(c *cobra.Command) (w hue.SceneWrite, err error) {
	f := c.Flags()
	if f.Changed("speed") {
		v, _ := f.GetFloat64("speed")
		if !(v >= 0 && v <= 1) {
			return w, usagef("speed must be between 0 and 1")
		}
		w.Speed = &v
	}
	if f.Changed("auto-dynamic") {
		v, _ := f.GetBool("auto-dynamic")
		w.AutoDynamic = &v
	}
	if f.Changed("palette") {
		colors, _ := f.GetStringSlice("palette")
		if len(colors) > 9 {
			return w, usagef("palette accepts at most nine colors")
		}
		entries := make([]hue.LightUpdate, 0, len(colors))
		for _, name := range colors {
			rgb, e := hue.ParseColor(name)
			if e != nil {
				return w, asUsage(e)
			}
			xy := hue.RGBToXY(rgb)
			entries = append(entries, hue.LightUpdate{Color: &hue.ColorState{XY: &xy}, Dimming: &hue.DimmingState{Brightness: 100}})
		}
		w.Palette, err = json.Marshal(map[string]any{"color": entries, "dimming": []any{}, "color_temperature": []any{}, "effects": []any{}})
	}
	return
}

func captureActions(c *cobra.Command, client *hue.Client, scope hue.ResourceReference, targets []string, settings hue.SceneLightSettings) ([]hue.SceneLightAction, error) {
	members, err := client.SceneGroupLights(c.Context(), scope)
	if err != nil {
		return nil, err
	}
	selected := members
	if len(targets) > 0 {
		selected = nil
		seen := map[string]bool{}
		for _, target := range targets {
			light, err := hue.FindSceneLight(members, target)
			if err != nil {
				return nil, err
			}
			if !seen[light.ID] {
				selected = append(selected, light)
				seen[light.ID] = true
			}
		}
	}
	if len(selected) == 0 {
		return nil, usagef("selected group contains no lights")
	}
	actions := make([]hue.SceneLightAction, 0, len(selected))
	for _, light := range selected {
		a := light.SnapshotAction()
		if err := settings.Apply(light, a.Action); err != nil {
			return nil, asUsage(err)
		}
		actions = append(actions, a)
	}
	return actions, nil
}

func createScene(c *cobra.Command, client *hue.Client, w hue.SceneWrite) error {
	scenes, err := client.Scenes.List(c.Context())
	if err != nil {
		return err
	}
	for _, scene := range scenes {
		if scene.Group == *w.Group && strings.EqualFold(strings.TrimSpace(scene.Name()), strings.TrimSpace(w.Metadata.Name)) {
			return usagef("scene %q already exists in this group", w.Metadata.Name)
		}
	}
	resp, err := client.Scenes.Create(c.Context(), w)
	if err != nil {
		return err
	}
	return writeMutationResponse(c, "Created", w.Metadata.Name, resp)
}

func newSceneCreateCommand() *cobra.Command {
	c := &cobra.Command{Use: "create <name>", Aliases: []string{"snapshot"}, Short: "Create a scene from current lights (alias: snapshot), optionally overriding settings", Args: cobra.ExactArgs(1), RunE: func(c *cobra.Command, args []string) error {
		if err := validSceneName(args[0]); err != nil {
			return err
		}
		w, err := scenePlayback(c)
		if err != nil {
			return err
		}
		settings, err := sceneLightSettings(c)
		if err != nil {
			return err
		}
		client, err := newClient()
		if err != nil {
			return err
		}
		scope := hue.ResourceReference{RType: hue.ResourceTypeRoom}
		if c.Flags().Changed("room") {
			target, _ := c.Flags().GetString("room")
			scope.RID, err = client.Rooms.ResolveTarget(c.Context(), target)
		} else {
			target, _ := c.Flags().GetString("zone")
			scope.RType = hue.ResourceTypeZone
			scope.RID, err = client.Zones.ResolveTarget(c.Context(), target)
		}
		if err != nil {
			return err
		}
		targets, _ := c.Flags().GetStringArray("light")
		w.Actions, err = captureActions(c, client, scope, targets, settings)
		if err != nil {
			return err
		}
		w.Group = &scope
		w.Metadata = &hue.NamedMetadata{Name: args[0]}
		return createScene(c, client, w)
	}}
	c.Flags().String("room", "", "room name or UUID")
	c.Flags().String("zone", "", "zone name or UUID")
	c.MarkFlagsOneRequired("room", "zone")
	c.MarkFlagsMutuallyExclusive("room", "zone")
	c.Flags().StringArray("light", nil, "include only this member light (repeatable)")
	addSceneLightFlags(c)
	addScenePlaybackFlags(c)
	return c
}

type sceneOperation func(*cobra.Command, *hue.Client, string, []string) error

func sceneTargetCommand(use, short string, nargs int, run sceneOperation) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(nargs), RunE: func(c *cobra.Command, args []string) error {
		client, err := newClient()
		if err != nil {
			return err
		}
		id, err := client.Scenes.ResolveTarget(c.Context(), args[0])
		if err != nil {
			return err
		}
		return run(c, client, id, args)
	}}
}

func updateScene(c *cobra.Command, client *hue.Client, id string, args []string) error {
	w, err := scenePlayback(c)
	if err != nil {
		return err
	}
	if c.Flags().Changed("name") {
		name, _ := c.Flags().GetString("name")
		if err := validSceneName(name); err != nil {
			return err
		}
		w.Metadata = &hue.NamedMetadata{Name: name}
	}
	if capture, _ := c.Flags().GetBool("capture"); capture {
		scene, err := client.Scenes.GetOne(c.Context(), id)
		if err != nil {
			return err
		}
		w.Actions, err = captureActions(c, client, scene.Group, nil, hue.SceneLightSettings{})
		if err != nil {
			return err
		}
	}
	if w.Metadata == nil && w.Speed == nil && w.AutoDynamic == nil && w.Palette == nil && w.Actions == nil {
		return usagef("provide --name, --capture, --palette, --speed or --auto-dynamic")
	}
	resp, err := client.Scenes.Update(c.Context(), id, w)
	if err != nil {
		return err
	}
	return writeResponse(c, args[0], resp)
}

func editSceneLight(c *cobra.Command, client *hue.Client, id string, args []string) error {
	scene, err := client.Scenes.GetOne(c.Context(), id)
	if err != nil {
		return err
	}
	members, err := client.SceneGroupLights(c.Context(), scene.Group)
	if err != nil {
		return err
	}
	light, err := hue.FindSceneLight(members, args[1])
	// A removed device can still have an action in an old scene.
	lightID := args[1]
	remove := c.Name() == "remove-light"
	if err == nil {
		lightID = light.ID
	} else if !remove {
		return err
	}
	actions := slices.Clone(scene.Actions)
	pos := slices.IndexFunc(actions, func(a hue.SceneLightAction) bool {
		return a.Target.RID == lightID && a.Target.RType == hue.ResourceTypeLight
	})
	if remove {
		if pos < 0 {
			if err != nil {
				return err
			}
			return usagef("scene has no action for %q", args[1])
		}
		actions = slices.Delete(actions, pos, pos+1)
	} else {
		settings, err := sceneLightSettings(c)
		if err != nil {
			return err
		}
		if settings == (hue.SceneLightSettings{}) {
			return usagef("provide at least one light setting")
		}
		if pos < 0 {
			pos = len(actions)
			actions = append(actions, hue.SceneLightAction{Target: hue.ResourceReference{RID: lightID, RType: hue.ResourceTypeLight}})
		}
		actions[pos].Action = maps.Clone(actions[pos].Action)
		if actions[pos].Action == nil {
			actions[pos].Action = map[string]any{}
		}
		if err := settings.Apply(light, actions[pos].Action); err != nil {
			return asUsage(err)
		}
	}
	// Hue replaces the whole action array, including other lights' edits.
	latest, err := client.Scenes.GetOne(c.Context(), id)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(latest.Actions, scene.Actions) {
		return errors.New("scene actions changed during the edit; retry with the current scene")
	}
	resp, err := client.Scenes.Update(c.Context(), id, hue.SceneWrite{Actions: actions})
	if err != nil {
		return err
	}
	return writeResponse(c, args[0], resp)
}

func init() {
	update := sceneTargetCommand("update <target>", "Edit scene settings or refresh its saved lights", 1, updateScene)
	update.Flags().String("name", "", "new scene name")
	update.Flags().Bool("capture", false, "replace all actions with the current lights of the scene's group")
	addScenePlaybackFlags(update)
	set := sceneTargetCommand("set-light <target> <light>", "Add or edit one stored light action", 2, editSceneLight)
	addSceneLightFlags(set)
	clone := sceneTargetCommand("clone <target> <name>", "Copy a scene in the same room or zone", 2, func(c *cobra.Command, client *hue.Client, id string, args []string) error {
		if err := validSceneName(args[1]); err != nil {
			return err
		}
		scene, err := client.Scenes.GetOne(c.Context(), id)
		if err != nil {
			return err
		}
		scene.Metadata.Name = args[1]
		return createScene(c, client, hue.SceneWrite{Metadata: &scene.Metadata, Group: &scene.Group, Actions: scene.Actions, Speed: scene.Speed, AutoDynamic: scene.AutoDynamic, Palette: scene.Palette})
	})
	del := sceneTargetCommand("delete <target>", "Delete a saved scene", 1, func(c *cobra.Command, client *hue.Client, id string, args []string) error {
		resp, err := client.Scenes.Delete(c.Context(), id)
		if err != nil {
			return err
		}
		return writeMutationResponse(c, "Deleted", args[0], resp)
	})
	sceneCmd.AddCommand(newSceneCreateCommand(), update, clone, del, set, sceneTargetCommand("remove-light <target> <light>", "Remove a light from a saved scene", 2, editSceneLight))
}
