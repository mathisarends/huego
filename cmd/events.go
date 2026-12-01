package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mathisarends/huego/internal/hue"
	"github.com/spf13/cobra"
)

// eventLine is one changed resource, flattened from the bridge's batched
// events so each output line stands on its own.
type eventLine struct {
	Time    time.Time        `json:"time"`
	Event   string           `json:"event"`
	EventID string           `json:"event_id,omitempty"`
	Type    hue.ResourceType `json:"type"`
	ID      string           `json:"id"`
	Name    string           `json:"name,omitempty"`
	Data    json.RawMessage  `json:"data"`
}

var eventResourceType = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

var eventsCmd = &cobra.Command{
	Use:   "events",
	Short: "Stream live changes from the bridge until interrupted",
	Long: "Stream live changes and reconnect after temporary failures. --type matches\n" +
		"resource types exactly, including types introduced by newer bridges.\n" +
		"Use --timeout to bound the wait and --limit to stop after matching records.\n" +
		"JSON is newline-delimited on stdout and diagnostics are NDJSON on stderr.\n" +
		"Names are a snapshot per connection. Changes while disconnected may be lost.",
	Example: "  huego events\n  huego events --type light,grouped_light --timeout 15s --limit 3 --json",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		types, _ := cmd.Flags().GetStringSlice("type")
		for _, kind := range types {
			if !eventResourceType.MatchString(kind) {
				return usagef("invalid event resource type %q", kind)
			}
		}
		timeout, _ := cmd.Flags().GetDuration("timeout")
		limit, _ := cmd.Flags().GetInt("limit")
		if timeout < 0 || limit < 0 {
			return usagef("--timeout and --limit must be nonnegative")
		}
		client, err := newClient()
		if err != nil {
			return err
		}
		ctx, cancel := eventContext(cmd.Context(), timeout)
		defer cancel()
		var (
			names     map[string]string
			count     int
			connected bool
			lastError error
		)
		err = client.WatchEvents(ctx, hue.EventWatch{
			Connected: func() error {
				connected = true
				var err error
				names, err = client.Names(ctx)
				if err != nil && ctx.Err() == nil {
					return writeProgress(cmd, "names_unavailable", err.Error(), 0)
				}
				return nil
			},
			Event: func(event hue.Event) error {
				if ctx.Err() != nil {
					return nil
				}
				for _, resource := range event.Resources() {
					if len(types) > 0 && !slices.Contains(types, string(resource.Type)) {
						continue
					}
					if err := writeEventLine(cmd, eventLine{
						Time: event.CreationTime, Event: event.Type, EventID: event.ID, Type: resource.Type,
						ID: resource.ID, Name: names[resource.ID], Data: resource.Raw,
					}); err != nil {
						return err
					}
					count++
					if limit > 0 && count == limit {
						cancel()
						break
					}
				}
				return nil
			},
			Disconnected: func(err error, retryIn time.Duration) error {
				connected, lastError = false, err
				return writeProgress(cmd, "reconnecting", fmt.Sprintf("event stream disconnected (%v); reconnecting in %s", err, retryIn), retryIn)
			},
		})
		if err != nil {
			return err
		}
		if timeout > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) && !connected && count == 0 {
			if lastError != nil {
				return lastError
			}
			return ctx.Err()
		}
		return nil
	},
}

func eventContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout > 0 {
		return context.WithTimeout(parent, timeout)
	}
	return context.WithCancel(parent)
}

func writeEventLine(cmd *cobra.Command, line eventLine) error {
	if written, err := writeJSON(cmd, line); written || err != nil {
		return err
	}
	label := line.Name
	if label == "" {
		label = line.ID
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s  %s  %s  %s  %s\n",
		line.Time.Local().Format(time.TimeOnly), line.Event, line.Type, label, summarizeChange(line.Data))
	return err
}

// summarizeChange renders the changed properties of an event resource,
// spelling out the common ones and passing the rest through as JSON.
func summarizeChange(data json.RawMessage) string {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return string(data)
	}
	for _, key := range []string{"id", "id_v1", "type", "owner"} {
		delete(fields, key)
	}

	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, summarizeField(key, fields[key]))
	}
	return strings.Join(parts, " ")
}

func summarizeField(key string, value json.RawMessage) string {
	switch key {
	case "on":
		var on hue.OnState
		if json.Unmarshal(value, &on) == nil {
			return onOff(on.On)
		}
	case "dimming":
		var dimming hue.DimmingState
		if json.Unmarshal(value, &dimming) == nil {
			return "brightness=" + percent(&dimming.Brightness)
		}
	case "color_temperature":
		var temperature hue.ColorTemperatureState
		if json.Unmarshal(value, &temperature) == nil && temperature.Mirek != nil {
			if kelvin, err := hue.MirekToKelvin(*temperature.Mirek); err == nil {
				return fmt.Sprintf("temperature=%dK", kelvin)
			}
		}
	case "motion", "temperature", "light", "contact_report", "button":
		var sensor hue.Sensor
		if json.Unmarshal([]byte(`{"`+key+`":`+string(value)+`}`), &sensor) == nil {
			if reading, ok := sensor.Reading(); ok {
				return sensorReadingText(key, reading)
			}
		}
	case "power_state":
		var power struct {
			BatteryLevel *int `json:"battery_level"`
		}
		if json.Unmarshal(value, &power) == nil && power.BatteryLevel != nil {
			return fmt.Sprintf("battery=%d%%", *power.BatteryLevel)
		}
	case "color":
		var color hue.ColorState
		if json.Unmarshal(value, &color) == nil && color.XY != nil {
			return "color=" + hue.XYToHex(*color.XY, 100)
		}
	}
	var text string
	if json.Unmarshal(value, &text) == nil {
		return key + "=" + text
	}
	return key + "=" + string(value)
}

// sensorReadingText renders a sensor event's reading; key is the event's
// field name, which differs from the sensor type for light levels and
// contacts.
func sensorReadingText(key string, reading hue.Reading) string {
	text := sensorView{Value: reading.Value, Unit: reading.Unit}.valueText()
	switch key {
	case "motion":
		return text
	case "light":
		key = "light_level"
	case "contact_report":
		key = "contact"
	}
	return key + "=" + strings.ReplaceAll(text, " ", "")
}

func init() {
	eventsCmd.Flags().StringSlice("type", nil, "only show these resource types, e.g. light,grouped_light,scene")
	eventsCmd.Flags().Duration("timeout", 0, "stop after this duration, including connection retries (0 waits indefinitely)")
	eventsCmd.Flags().Int("limit", 0, "stop after this many matching resource records (0 is unlimited)")
	rootCmd.AddCommand(eventsCmd)
}
