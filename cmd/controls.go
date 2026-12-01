package cmd

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/mathisarends/huego/internal/hue"
	"github.com/spf13/cobra"
)

type controlTarget interface {
	hue.Controllable
	ResolveTarget(ctx context.Context, target string) (string, error)
}

type lightUpdateFlags struct {
	on, off, toggle            bool
	color, temperature, effect string
	delta                      float64
}

func addControlCommands(parent *cobra.Command, target func(*hue.Client) controlTarget, targeted bool) {
	suffix := ""
	count := 0
	if targeted {
		suffix = " <target>"
		count = 1
	}
	label := func(args []string) string {
		if targeted {
			return args[0]
		}
		return parent.Name()
	}
	var options lightUpdateFlags
	update := &cobra.Command{
		Use:   "update" + suffix,
		Short: "Apply light settings together",
		Long: "Apply light settings together. Positive brightness, color, temperature, or a\n" +
			"positive brightness delta turn on the target unless power is explicit. Zero\n" +
			"brightness turns it off. Choose one power flag and one of color, temperature,\n" +
			"and effect where supported. RGB sets chromaticity and --brightness sets dimming.\n" +
			"The bridge checks live settings. Selecting an effect first reads the light's\n" +
			"advertised effect format.\n\n" +
			"Before retrying an unconfirmed toggle or brightness delta, read the current\n" +
			"state. Repeating either operation applies it again.",
		Args: cobra.ExactArgs(count),
		RunE: func(cmd *cobra.Command, args []string) error {
			patch, err := options.patch(cmd)
			if err != nil {
				return err
			}
			name := label(args)
			client, id, err := resolveTarget(cmd, target, name)
			if err != nil {
				return err
			}
			if patch.Effects != nil {
				light, err := client.Lights.GetOne(cmd.Context(), id)
				if err != nil {
					return err
				}
				if err := light.ApplyEffect(&patch, patch.Effects.Effect); err != nil {
					return err
				}
			}
			if options.toggle {
				on, err := target(client).IsOn(cmd.Context(), id)
				if err != nil {
					return err
				}
				patch.On = &hue.OnState{On: !on}
			}
			resp, err := target(client).Apply(cmd.Context(), id, patch)
			if err != nil {
				return err
			}
			if parent != lightCmd {
				kind := parent.Name()
				if parent == homeCmd {
					kind = string(hue.ResourceTypeBridgeHome)
				}
				return writeMutationResponse(cmd, "Updated", name, resp, serviceRef{ID: id, Type: kind})
			}
			return writeResponse(cmd, name, resp)
		},
	}
	exampleTarget := parent.Name() + " update"
	if targeted {
		exampleTarget += " <target>"
	}
	update.Example = "  huego " + exampleTarget + " --on=false --brightness 40\n  huego " + exampleTarget + " --brightness-delta -10"
	flags := update.Flags()
	flags.BoolVar(&options.on, "on", false, "turn on")
	flags.BoolVar(&options.off, "off", false, "turn off")
	flags.BoolVar(&options.toggle, "toggle", false, "invert the current power state")
	flags.Float64Var(&options.delta, "brightness-delta", 0, "relative brightness change in percentage points (-100 to 100)")
	names := hue.ColorNames()
	names = slices.DeleteFunc(names, func(name string) bool { return name == "black" })
	slices.Sort(names)
	flags.StringVar(&options.color, "color", "", "hex RGB or color name ("+strings.Join(names, ", ")+")")
	flags.StringVar(&options.temperature, "temperature", "", "white color temperature in kelvin (2000-6536)")
	addBrightnessFlag(update)
	addTransitionFlag(update)
	_ = update.RegisterFlagCompletionFunc("color", cobra.FixedCompletions(names, cobra.ShellCompDirectiveNoFileComp))
	if parent == lightCmd {
		flags.StringVar(&options.effect, "effect", "", "light effect name, or none to stop")
		_ = update.RegisterFlagCompletionFunc("effect", func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) != 1 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return lightEffects(cmd, args[0])
		})
	}

	identify := &cobra.Command{
		Use:   "identify" + suffix,
		Short: "Make the lights breathe so they can be found physically",
		Args:  cobra.ExactArgs(count),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := label(args)
			client, id, err := resolveTarget(cmd, target, name)
			if err != nil {
				return err
			}
			resp, err := hue.Identify(cmd.Context(), target(client), id)
			if err != nil {
				return err
			}
			return writeResponse(cmd, name, resp)
		},
	}
	parent.AddCommand(update, identify)
}

func (o lightUpdateFlags) patch(cmd *cobra.Command) (hue.LightUpdate, error) {
	var patch hue.LightUpdate
	flags := cmd.Flags()
	brightness, transition, err := brightnessAndTransitionFlags(cmd)
	if err != nil {
		return patch, err
	}
	explicitOn := flags.Changed("on")
	if explicitOn && o.off || o.toggle && (explicitOn || o.off) {
		return patch, usagef("choose one of --on, --off and --toggle")
	}
	if flags.Changed("effect") && (flags.Changed("color") || flags.Changed("temperature")) {
		return patch, usagef("choose one of --color, --temperature and --effect")
	}
	change := hue.StateChange{Brightness: brightness, Transition: transition}
	if flags.Changed("color") {
		xy, err := hue.ParseColorXY(o.color)
		if err != nil {
			return patch, asUsage(err)
		}
		change.Color = &xy
	}
	if flags.Changed("temperature") {
		k, err := parseKelvin(o.temperature)
		if err != nil {
			return patch, asUsage(err)
		}
		change.Kelvin = &k
	}
	if o.toggle && brightness != nil && *brightness == 0 {
		return patch, usagef("zero brightness turns off the light")
	}
	if explicitOn {
		change.On = &o.on
	} else if o.off || o.delta > 0 {
		on := !o.off
		change.On = &on
	}
	effect := hue.NormalizeEffect(o.effect)
	if flags.Changed("effect") && effect == "" {
		return patch, usagef("--effect requires a name or none")
	}
	patch, err = change.LightingUpdate()
	if err != nil {
		return patch, asUsage(err)
	}
	if flags.Changed("brightness-delta") {
		if brightness != nil {
			return patch, usagef("choose either --brightness or --brightness-delta")
		}
		if !(o.delta >= -100 && o.delta <= 100) || o.delta == 0 {
			return patch, usagef("--brightness-delta must be nonzero and between -100 and 100")
		}
		direction := hue.DimmingDeltaUp
		if o.delta < 0 {
			direction = hue.DimmingDeltaDown
		}
		patch.DimmingDelta = &hue.DimmingDelta{Action: direction, BrightnessDelta: math.Abs(o.delta)}
	}
	if flags.Changed("effect") {
		patch.Effects = &hue.EffectsState{Effect: effect}
	}
	if patch.On == nil && patch.DimmingDelta == nil && patch.Effects == nil && !o.toggle {
		return patch, usagef("specify a light setting to update")
	}
	return patch, nil
}

func resolveTarget(cmd *cobra.Command, target func(*hue.Client) controlTarget, arg string) (*hue.Client, string, error) {
	client, err := newClient()
	if err != nil {
		return nil, "", err
	}
	id, err := target(client).ResolveTarget(cmd.Context(), arg)
	if err != nil {
		return nil, "", err
	}
	return client, id, nil
}

func addBrightnessFlag(cmd *cobra.Command) {
	cmd.Flags().Float64P("brightness", "b", 0, "brightness in percent (0-100)")
}

func addTransitionFlag(cmd *cobra.Command) {
	cmd.Flags().Float64P("transition", "t", 0, "fade duration in seconds")
}

func brightnessAndTransitionFlags(cmd *cobra.Command) (brightness, transition *float64, err error) {
	if cmd.Flags().Lookup("brightness") != nil && cmd.Flags().Changed("brightness") {
		v, err := cmd.Flags().GetFloat64("brightness")
		if err != nil {
			return nil, nil, err
		}
		if !(v >= 0 && v <= 100) {
			return nil, nil, usagef("brightness must be between 0 and 100")
		}
		brightness = &v
	}
	if cmd.Flags().Lookup("transition") != nil && cmd.Flags().Changed("transition") {
		v, err := cmd.Flags().GetFloat64("transition")
		if err != nil {
			return nil, nil, err
		}
		if !(v >= 0 && v <= math.MaxInt32/1000.0) {
			return nil, nil, usagef("transition must be between 0 and %g seconds", math.MaxInt32/1000.0)
		}
		transition = &v
	}
	return brightness, transition, nil
}

func newSwitchUpdate(use, short, flag, help string, apply func(*cobra.Command, *hue.Client, string, bool) error) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed(flag) {
				return usagef("specify --%s true or false", flag)
			}
			client, err := newClient()
			if err != nil {
				return err
			}
			value, _ := cmd.Flags().GetBool(flag)
			return apply(cmd, client, args[0], value)
		},
	}
	addBoolSetting(cmd, flag, help)
	return cmd
}

func addBoolSetting(cmd *cobra.Command, flag, help string) {
	cmd.Flags().Bool(flag, false, help+" (`true|false`)")
	cmd.Flags().Lookup(flag).NoOptDefVal = ""
	_ = cmd.RegisterFlagCompletionFunc(flag, cobra.FixedCompletions([]string{"true", "false"}, cobra.ShellCompDirectiveNoFileComp))
}
