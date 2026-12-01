package cmd

import (
	"github.com/mathisarends/huego/internal/hue"
	"github.com/spf13/cobra"
)

type smartSceneView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Group  string `json:"group,omitempty"`
	Target string `json:"target"`
	State  string `json:"state"`
	Active *bool  `json:"active"`
}

func newSmartSceneView(s hue.SmartScene) smartSceneView {
	target := s.PickerTarget
	if target == "" {
		target = s.ID
	}
	view := smartSceneView{ID: s.ID, Name: s.GetName(), Group: s.GroupName, Target: target, State: string(s.State)}
	if s.State == hue.SmartSceneActive || s.State == hue.SmartSceneInactive {
		active := s.State == hue.SmartSceneActive
		view.Active = &active
	}
	return view
}

var smartSceneListing = listing[smartSceneView]{
	headers: []string{"NAME", "GROUP", "STATE", "ID"},
	row: func(v smartSceneView) []string {
		return []string{v.Name, orDash(v.Group), orDash(v.State), v.ID}
	},
	name: func(v smartSceneView) string { return v.Target },
}

func (v smartSceneView) fields() []field {
	return []field{
		{"Name", v.Name},
		{"ID", v.ID},
		{"Group", v.Group},
		{"State", v.State},
	}
}

var smartSceneCmd = &cobra.Command{
	Use:     "smart-scene",
	Aliases: []string{"smart-scenes", "smartscene"},
	Short:   "Inspect, start, and stop smart scenes that follow the time of day",
}

var smartSceneListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls"},
	Short:   "List smart scenes with the room or zone they belong to",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := newClient()
		if err != nil {
			return err
		}
		group, _ := cmd.Flags().GetString("group")
		scenes, err := client.SmartScenes.ListInGroup(cmd.Context(), group)
		if err != nil {
			return err
		}
		return writeList(cmd, mapViews(scenes, newSmartSceneView), smartSceneListing)
	},
}

var smartSceneGetCmd = &cobra.Command{
	Use:   "get <target>",
	Short: "Show one smart scene",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := newClient()
		if err != nil {
			return err
		}
		scene, err := client.SmartScenes.GetWithGroupName(cmd.Context(), args[0])
		if err != nil {
			return err
		}
		view := newSmartSceneView(scene)
		return writeDetails(cmd, view, view.fields())
	},
}

func newSmartSceneUpdateCommand() *cobra.Command {
	return newSwitchUpdate("update <target>", "Update a smart scene's active state", "active", "start or stop following the schedule", func(cmd *cobra.Command, client *hue.Client, target string, active bool) error {
		id, err := client.SmartScenes.ResolveTarget(cmd.Context(), target)
		if err != nil {
			return err
		}
		resp, err := client.SmartScenes.SetActive(cmd.Context(), id, active)
		if err != nil {
			return err
		}
		return writeResponse(cmd, target, resp)
	})
}

func init() {
	addNamesFlag(smartSceneListCmd)
	smartSceneListCmd.Flags().String("group", "", "only smart scenes of this room or zone")
	smartSceneCmd.AddCommand(
		smartSceneListCmd,
		smartSceneGetCmd,
		newSmartSceneUpdateCommand(),
	)
	rootCmd.AddCommand(smartSceneCmd)
}
