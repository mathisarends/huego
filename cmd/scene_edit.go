package cmd

import (
	"encoding/json"
	"fmt"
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

func addScenePlaybackFlags(c *cobra.Command) {
	c.Flags().Float64("speed", 0, "dynamic palette speed (0–1)")
	addBoolSetting(c, "auto-dynamic", "start the palette on normal activation")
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
			xy, e := hue.ParseColorXY(name)
			if e != nil {
				return w, asUsage(e)
			}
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

func checkSceneName(c *cobra.Command, client *hue.Client, group hue.ResourceReference, name, exceptID string) error {
	scenes, err := client.Scenes.List(c.Context())
	if err != nil {
		return err
	}
	var matches []string
	for _, scene := range scenes {
		if scene.ID != exceptID && scene.Group == group && sameSceneName(scene.Name(), name) {
			matches = append(matches, scene.ID)
		}
	}
	if len(matches) > 0 {
		slices.Sort(matches)
		return &targetError{code: "already_exists", targetID: exceptID, candidates: slices.Compact(matches), message: fmt.Sprintf("scene %q already exists in this group", name)}
	}
	return nil
}

func createScene(c *cobra.Command, client *hue.Client, w hue.SceneWrite) error {
	if err := checkSceneName(c, client, *w.Group, w.Metadata.Name, ""); err != nil {
		return err
	}
	resp, err := client.Scenes.Create(c.Context(), w)
	if err != nil {
		return err
	}
	return writeMutationResponse(c, "Created", w.Metadata.Name, resp)
}

func sceneStartingPoint(c *cobra.Command, client *hue.Client) (hue.Scene, error) {
	f := c.Flags()
	if f.Changed("from") {
		target, _ := f.GetString("from")
		return client.Scenes.GetTarget(c.Context(), target)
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
		Long: "Create a saved scene. Choose --room, --zone, or --from for a saved scene in\n" +
			"its original group. Supply per-light settings, --actions with a CLIP action\n" +
			"array, or --capture to save the current group. Use scene activate to apply it.\n\n" +
			sceneSettingsHelp,
		Example: "  huego scene create Reading --room Office --on Desk --brightness Desk=65 --off Strip\n" +
			"  huego scene create Evening --room Office --capture\n" +
			"  huego scene activate Office/Evening",
		RunE: func(c *cobra.Command, args []string) error {
			if err := validSceneName(args[0]); err != nil {
				return err
			}
			for _, flag := range []string{"room", "zone", "from"} {
				value, _ := c.Flags().GetString(flag)
				if c.Flags().Changed(flag) && strings.TrimSpace(value) == "" {
					return usagef("--%s requires a name or ID", flag)
				}
			}
			in, err := readSceneActionInput(c)
			if err != nil {
				return err
			}
			w, err := scenePlayback(c, hue.SceneWrite{})
			if err != nil {
				return err
			}
			if !c.Flags().Changed("from") && !in.changed() {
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
			w.Group, w.Metadata, w.Actions = &scene.Group, &scene.Metadata, scene.Actions
			if w.Speed == nil {
				w.Speed = scene.Speed
			}
			if w.AutoDynamic == nil {
				w.AutoDynamic = scene.AutoDynamic
			}
			if w.Palette == nil {
				w.Palette = scene.Palette
			}
			if in.changed() {
				w.Actions, err = sceneActions(c, client, scene, in)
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

func updateScene(c *cobra.Command, args []string) error {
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
	in, err := readSceneActionInput(c)
	if err != nil {
		return err
	}
	if w.Metadata == nil && w.Speed == nil && w.AutoDynamic == nil && w.Palette == nil && !in.changed() {
		return usagef("provide light edits, --capture, or scene settings to update")
	}
	client, err := newClient()
	if err != nil {
		return err
	}
	scene, err := client.Scenes.GetTarget(c.Context(), args[0])
	if err != nil {
		return err
	}
	if w.Metadata != nil && !sameSceneName(scene.Name(), w.Metadata.Name) {
		if err := checkSceneName(c, client, scene.Group, w.Metadata.Name, scene.ID); err != nil {
			return err
		}
	}
	if in.changed() {
		w.Actions, err = sceneActions(c, client, scene, in)
		if err != nil {
			return err
		}
		// Hue replaces the whole action array, including other lights' edits.
		latest, err := client.Scenes.GetOne(c.Context(), scene.ID)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(latest.Actions, scene.Actions) {
			return &targetError{code: "conflict", targetID: scene.ID, message: "scene actions changed during the edit; read the current scene before retrying"}
		}
	}
	resp, err := client.Scenes.Update(c.Context(), scene.ID, w)
	if err != nil {
		return err
	}
	return writeResponse(c, args[0], resp)
}

func sameSceneName(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

const sceneSettingsHelp = "For each light, choose one of color, temperature, and effect. Positive brightness,\n" +
	"color, or temperature imply on unless you specify power. Zero brightness means\n" +
	"off. Use --brightness for dimming and --color for chromaticity. Scene flags\n" +
	"check the selected light's advertised capabilities before saving."

func init() {
	update := &cobra.Command{
		Use: "update <target>", Short: "Edit saved light actions and playback settings",
		Long: "Edit a saved scene. --actions patches the supplied lights and fields. Use\n" +
			"--replace-actions to supply the entire array. Serialize edits to the same scene.\n\n" + sceneSettingsHelp,
		Args: cobra.ExactArgs(1), RunE: updateScene,
	}
	update.Flags().String("name", "", "new scene name")
	update.Flags().StringArray("remove-light", nil, "remove this light from the scene (repeatable)")
	_ = update.RegisterFlagCompletionFunc("remove-light", storedSceneLights)
	addSceneLightFlags(update)
	update.MarkFlagsMutuallyExclusive("replace-actions", "remove-light")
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
