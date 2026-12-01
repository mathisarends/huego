package hue

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// ResourceType identifies the kind of a resource or reference on the bridge.
// Only the subset huego works with is enumerated; the bridge reports many more.
type ResourceType string

const (
	ResourceTypeLight        ResourceType = "light"
	ResourceTypeGroupedLight ResourceType = "grouped_light"
	ResourceTypeRoom         ResourceType = "room"
	ResourceTypeZone         ResourceType = "zone"
	ResourceTypeScene        ResourceType = "scene"
	ResourceTypeDevice       ResourceType = "device"
	ResourceTypeBridgeHome   ResourceType = "bridge_home"
)

type ResourceReference struct {
	RID   string       `json:"rid"`
	RType ResourceType `json:"rtype"`
}

type ResourceIdentifier = ResourceReference

type ResponseError struct {
	Description string `json:"description"`
}

type APIResponse[T any] struct {
	Errors []ResponseError `json:"errors"`
	Data   []T             `json:"data"`
}

func (r APIResponse[T]) responseErrors() []ResponseError { return r.Errors }

type NamedMetadata struct {
	Name      string             `json:"name"`
	Archetype string             `json:"archetype,omitempty"`
	Image     *ResourceReference `json:"image,omitempty"`
	AppData   string             `json:"appdata,omitempty"`
}

type OnState struct {
	On bool `json:"on"`
}

type DimmingState struct {
	Brightness  float64  `json:"brightness"`
	MinDimLevel *float64 `json:"min_dim_level,omitempty"`
}

type DimmingDeltaAction string

const (
	DimmingDeltaUp   DimmingDeltaAction = "up"
	DimmingDeltaDown DimmingDeltaAction = "down"
	DimmingDeltaStop DimmingDeltaAction = "stop"
)

type DimmingDelta struct {
	Action          DimmingDeltaAction `json:"action"`
	BrightnessDelta float64            `json:"brightness_delta,omitempty"`
}

type MirekSchema struct {
	Minimum int `json:"mirek_minimum"`
	Maximum int `json:"mirek_maximum"`
}

type ColorTemperatureState struct {
	Mirek       *int         `json:"mirek,omitempty"`
	MirekValid  bool         `json:"mirek_valid,omitempty"`
	MirekSchema *MirekSchema `json:"mirek_schema,omitempty"`
}

type ColorXY struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type ColorState struct {
	XY        *ColorXY `json:"xy,omitempty"`
	GamutType string   `json:"gamut_type,omitempty"`
}

type DynamicsState struct {
	Duration *int `json:"duration,omitempty"`
}

type AlertState struct {
	Action string `json:"action,omitempty"`
}

// EffectNone stops a running effect.
const EffectNone = "no_effect"

type EffectsState struct {
	Effect       string   `json:"effect,omitempty"`
	Status       string   `json:"status,omitempty"`
	EffectValues []string `json:"effect_values,omitempty"`
}

type Light struct {
	Gradient *struct {
		Points []json.RawMessage `json:"points"`
		Mode   string            `json:"mode"`
	} `json:"gradient,omitempty"`
	EffectsV2 *struct {
		Action struct {
			EffectValues []string `json:"effect_values"`
		} `json:"action"`
		Status struct {
			Effect     string          `json:"effect"`
			Parameters json.RawMessage `json:"parameters,omitempty"`
		} `json:"status"`
	} `json:"effects_v2,omitempty"`
	ID               string                 `json:"id"`
	Metadata         NamedMetadata          `json:"metadata"`
	Owner            ResourceReference      `json:"owner"`
	On               OnState                `json:"on"`
	Dimming          *DimmingState          `json:"dimming,omitempty"`
	ColorTemperature *ColorTemperatureState `json:"color_temperature,omitempty"`
	Color            *ColorState            `json:"color,omitempty"`
	Effects          *EffectsState          `json:"effects,omitempty"`
	RoomName         string                 `json:"-"`
}

func (l Light) Name() string    { return l.Metadata.Name }
func (l Light) IsOn() bool      { return l.On.On }
func (l Light) GetID() string   { return l.ID }
func (l Light) GetName() string { return l.Metadata.Name }

func (l Light) Brightness() *float64 {
	if l.Dimming == nil {
		return nil
	}
	brightness := l.Dimming.Brightness
	return &brightness
}

// Kelvin is the current color temperature, or nil while the light shows an
// xy color (the bridge then reports mirek_valid=false).
func (l Light) Kelvin() *int {
	ct := l.ColorTemperature
	if ct == nil || !ct.MirekValid || ct.Mirek == nil {
		return nil
	}
	kelvin, err := MirekToKelvin(*ct.Mirek)
	if err != nil {
		return nil
	}
	return &kelvin
}

// Hex is the current xy color as #rrggbb at full brightness, or "" while
// the light is in color temperature mode or cannot show color.
func (l Light) Hex() string {
	if l.Kelvin() != nil || l.Color == nil || l.Color.XY == nil {
		return ""
	}
	return XYToHex(*l.Color.XY, 100)
}

// KelvinRange is the supported color temperature range, or nil for lights
// without color temperature support.
func (l Light) KelvinRange() *[2]int {
	ct := l.ColorTemperature
	if ct == nil || ct.MirekSchema == nil || ct.MirekSchema.Minimum <= 0 || ct.MirekSchema.Maximum <= 0 {
		return nil
	}
	warmest, _ := MirekToKelvin(ct.MirekSchema.Maximum)
	coolest, _ := MirekToKelvin(ct.MirekSchema.Minimum)
	return &[2]int{warmest, coolest}
}

func (l Light) SupportsColor() bool { return l.Color != nil }

func (l Light) SupportsTemperature() bool { return l.ColorTemperature != nil }

func (l Light) SupportsDimming() bool { return l.Dimming != nil }

// ActiveEffect is the running effect, or "" when none is active.
func (l Light) ActiveEffect() string {
	status := ""
	if l.Effects != nil {
		status = l.Effects.Status
	}
	if l.EffectsV2 != nil && l.EffectsV2.Status.Effect != "" {
		status = l.EffectsV2.Status.Effect
	}
	if status == EffectNone {
		return ""
	}
	return status
}

func NormalizeEffect(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "off" || name == "none" {
		return EffectNone
	}
	return name
}

func (l Light) SupportedEffects() []string {
	var values []string
	if l.Effects != nil {
		values = append(values, l.Effects.EffectValues...)
	}
	if l.EffectsV2 != nil {
		values = append(values, l.EffectsV2.Action.EffectValues...)
	}
	slices.Sort(values)
	return slices.DeleteFunc(slices.Compact(values), func(effect string) bool { return effect == EffectNone })
}

type EffectAction struct {
	Action EffectsState `json:"action"`
}

func (l Light) ApplyEffect(patch *LightUpdate, effect string) error {
	switch {
	case l.EffectsV2 != nil && (slices.Contains(l.EffectsV2.Action.EffectValues, effect) || effect == EffectNone):
		patch.EffectsV2 = &EffectAction{Action: EffectsState{Effect: effect}}
		patch.Effects = nil
	case l.Effects != nil && (slices.Contains(l.Effects.EffectValues, effect) || effect == EffectNone):
		patch.Effects = &EffectsState{Effect: effect}
		patch.EffectsV2 = nil
	default:
		return &UnsupportedSettingError{TargetID: l.ID, Message: fmt.Sprintf("light %q does not support effect %q; supported: %s", l.Name(), effect, strings.Join(l.SupportedEffects(), ", "))}
	}
	return nil
}

// LightUpdate is a partial update: only non-nil fields are sent to the bridge.
type LightUpdate struct {
	EffectsV2        *EffectAction          `json:"effects_v2,omitempty"`
	On               *OnState               `json:"on,omitempty"`
	Dimming          *DimmingState          `json:"dimming,omitempty"`
	DimmingDelta     *DimmingDelta          `json:"dimming_delta,omitempty"`
	ColorTemperature *ColorTemperatureState `json:"color_temperature,omitempty"`
	Color            *ColorState            `json:"color,omitempty"`
	Dynamics         *DynamicsState         `json:"dynamics,omitempty"`
	Alert            *AlertState            `json:"alert,omitempty"`
	Effects          *EffectsState          `json:"effects,omitempty"`
}

type Group struct {
	ID       string              `json:"id"`
	Metadata NamedMetadata       `json:"metadata"`
	Children []ResourceReference `json:"children"`
	Services []ResourceReference `json:"services"`
	Type     ResourceType        `json:"type"`
	State    *GroupedLight       `json:"-"`
	Lights   []Light             `json:"-"`
}

func (g Group) Name() string    { return g.Metadata.Name }
func (g Group) GetID() string   { return g.ID }
func (g Group) GetName() string { return g.Metadata.Name }

func (g Group) Power() *bool {
	if g.State == nil || g.State.On == nil {
		return nil
	}
	return &g.State.On.On
}

// Brightness is the bridge's aggregate brightness over the group's lights
// that are on, or nil when no state has been loaded.
func (g Group) Brightness() *float64 {
	if g.State == nil || g.State.Dimming == nil {
		return nil
	}
	brightness := g.State.Dimming.Brightness
	return &brightness
}

// Contains reports whether a light belongs to the group. Rooms list devices
// as children and zones list light services, so both are checked.
func (g Group) Contains(light Light) bool {
	for _, child := range g.Children {
		switch child.RType {
		case ResourceTypeLight:
			if child.RID == light.ID {
				return true
			}
		case ResourceTypeDevice:
			if child.RID == light.Owner.RID {
				return true
			}
		}
	}
	return false
}

func (g Group) groupedLightID() string {
	for _, service := range g.Services {
		if service.RType == ResourceTypeGroupedLight {
			return service.RID
		}
	}
	return ""
}

type GroupedLight struct {
	ID               string                 `json:"id"`
	Owner            *ResourceReference     `json:"owner,omitempty"`
	On               *OnState               `json:"on,omitempty"`
	Dimming          *DimmingState          `json:"dimming,omitempty"`
	ColorTemperature *ColorTemperatureState `json:"color_temperature,omitempty"`
	Color            *ColorState            `json:"color,omitempty"`
}

func (g *GroupedLight) UnmarshalJSON(data []byte) error {
	type groupedLight GroupedLight
	var raw struct {
		groupedLight
		On *struct {
			On *bool `json:"on"`
		} `json:"on"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*g = GroupedLight(raw.groupedLight)
	if raw.On != nil && raw.On.On != nil {
		g.On = &OnState{On: *raw.On.On}
	}
	return nil
}

type SceneStatusValue string

const (
	SceneStatusActive         SceneStatusValue = "active"
	SceneStatusInactive       SceneStatusValue = "inactive"
	SceneStatusStatic         SceneStatusValue = "static"
	SceneStatusDynamicPalette SceneStatusValue = "dynamic_palette"
)

type SceneStatus struct {
	Active *SceneStatusValue `json:"active,omitempty"`
}

type Scene struct {
	Actions     []SceneLightAction `json:"actions,omitempty"`
	Palette     json.RawMessage    `json:"palette,omitempty"`
	Speed       *float64           `json:"speed,omitempty"`
	AutoDynamic *bool              `json:"auto_dynamic,omitempty"`
	ID          string             `json:"id"`
	Metadata    NamedMetadata      `json:"metadata"`
	Group       ResourceReference  `json:"group"`
	Status      *SceneStatus       `json:"status,omitempty"`
	GroupName   string             `json:"-"`
}

func (s Scene) Name() string { return s.Metadata.Name }

// QualifiedName is "<room or zone>/<scene>", which stays unique when several
// rooms share a scene name. It falls back to the plain name until GroupName
// has been filled in.
func (s Scene) QualifiedName() string {
	if s.GroupName == "" {
		return s.Metadata.Name
	}
	return s.GroupName + "/" + s.Metadata.Name
}

func (s Scene) GetID() string   { return s.ID }
func (s Scene) GetName() string { return s.Metadata.Name }

type SceneAction string

const (
	SceneActionActive         SceneAction = "active"
	SceneActionDynamicPalette SceneAction = "dynamic_palette"
	SceneActionStatic         SceneAction = "static"
)

type SceneRecall struct {
	Action   SceneAction   `json:"action"`
	Duration *int          `json:"duration,omitempty"`
	Dimming  *DimmingState `json:"dimming,omitempty"`
}

type SceneRecallRequest struct {
	Recall SceneRecall `json:"recall"`
}
