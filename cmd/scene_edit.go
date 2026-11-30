package cmd

import (
	"encoding/json"
	"errors"
	"reflect"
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

func addScenePlaybackFlags(c *cobra.Command) {
	c.Flags().Float64("speed", 0, "dynamic palette speed (0–1)")
	c.Flags().Bool("auto-dynamic", false, "start the palette on normal activation")
	c.Flags().StringSlice("palette", nil, "replace the palette with up to nine comma-separated color names or hex values")
}

func scenePlayback(c *cobra.Command, w hue.SceneWrite) (hue.SceneWrite, error) {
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
		palette, err := json.Marshal(map[string]any{"color": entries, "dimming": []any{}, "color_temperature": []any{}, "effects": []any{}})
		if err != nil {
			return w, err
		}
		w.Palette = palette
	}
	return w, nil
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

func wantsSceneActions(c *cobra.Command) bool {
	capture, _ := c.Flags().GetBool("capture")
	return capture || hasSceneLightFlags(c) || c.Flags().Changed("remove-light")
}

func sceneStartingPoint(c *cobra.Command, client *hue.Client) (hue.Scene, error) {
	f := c.Flags()
	if f.Changed("from") {
		target, _ := f.GetString("from")
		id, err := client.Scenes.ResolveTarget(c.Context(), target)
		if err != nil {
			return hue.Scene{}, err
		}
		return client.Scenes.GetOne(c.Context(), id)
	}
	var scope hue.ResourceReference
	var err error
	if f.Changed("room") {
		target, _ := f.GetString("room")
		scope.RType = hue.ResourceTypeRoom
		scope.RID, err = client.Rooms.ResolveTarget(c.Context(), target)
	} else {
		target, _ := f.GetString("zone")
		scope.RType = hue.ResourceTypeZone
		scope.RID, err = client.Zones.ResolveTarget(c.Context(), target)
	}
	return hue.Scene{Group: scope}, err
}

func newSceneCreateCommand() *cobra.Command {
	c := &cobra.Command{
		Use: "create <name>", Short: "Create a scene with per-light settings", Args: cobra.ExactArgs(1),
		Example: "  huego scene create Reading --room Office --on Desk --brightness Desk=65 --off Strip\n" +
			"  huego scene create Evening --room Office --capture",
		RunE: func(c *cobra.Command, args []string) error {
			if err := validSceneName(args[0]); err != nil {
				return err
			}
			if !c.Flags().Changed("from") && !wantsSceneActions(c) {
				return usagef("specify light settings or use --capture to save the current group")
			}
			client, err := newClient()
			if err != nil {
				return err
			}
			scene, err := sceneStartingPoint(c, client)
			if err != nil {
				return err
			}
			scene.Metadata.Name = args[0]
			w, err := scenePlayback(c, hue.SceneWrite{Group: &scene.Group, Metadata: &scene.Metadata, Actions: scene.Actions, Speed: scene.Speed, AutoDynamic: scene.AutoDynamic, Palette: scene.Palette})
			if err != nil {
				return err
			}
			if wantsSceneActions(c) {
				w.Actions, err = sceneActions(c, client, scene)
				if err != nil {
					return err
				}
			}
			if w.Actions == nil {
				w.Actions = []hue.SceneLightAction{}
			}
			return createScene(c, client, w)
		},
	}
	c.Flags().String("room", "", "room name or UUID")
	c.Flags().String("zone", "", "zone name or UUID")
	c.Flags().String("from", "", "copy a saved scene in its original group")
	c.MarkFlagsOneRequired("room", "zone", "from")
	c.MarkFlagsMutuallyExclusive("room", "zone", "from")
	addSceneLightFlags(c)
	addScenePlaybackFlags(c)
	return c
}

type sceneOperation func(*cobra.Command, *hue.Client, string, []string) error

func sceneTargetCommand(use, short string, run sceneOperation) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(1), RunE: func(c *cobra.Command, args []string) error {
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
	w, err := scenePlayback(c, hue.SceneWrite{})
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
	if wantsSceneActions(c) {
		scene, err := client.Scenes.GetOne(c.Context(), id)
		if err != nil {
			return err
		}
		w.Actions, err = sceneActions(c, client, scene)
		if err != nil {
			return err
		}
		// Hue replaces the whole action array, including other lights' edits.
		latest, err := client.Scenes.GetOne(c.Context(), id)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(latest.Actions, scene.Actions) {
			return errors.New("scene actions changed during the edit; retry with the current scene")
		}
	}
	if w.Metadata == nil && w.Speed == nil && w.AutoDynamic == nil && w.Palette == nil && w.Actions == nil {
		return usagef("provide light edits, --capture, or scene settings to update")
	}
	resp, err := client.Scenes.Update(c.Context(), id, w)
	if err != nil {
		return err
	}
	return writeResponse(c, args[0], resp)
}

func init() {
	update := sceneTargetCommand("update <target>", "Edit saved light actions and playback settings", updateScene)
	update.Flags().String("name", "", "new scene name")
	update.Flags().StringArray("remove-light", nil, "remove this light from the scene (repeatable)")
	addSceneLightFlags(update)
	addScenePlaybackFlags(update)
	del := sceneTargetCommand("delete <target>", "Delete a saved scene", func(c *cobra.Command, client *hue.Client, id string, args []string) error {
		resp, err := client.Scenes.Delete(c.Context(), id)
		if err != nil {
			return err
		}
		return writeMutationResponse(c, "Deleted", args[0], resp)
	})
	sceneCmd.AddCommand(newSceneCreateCommand(), update, del)
}
