package hue

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
)

type SceneLightAction struct {
	Target ResourceReference `json:"target"`
	Action map[string]any    `json:"action"`
}

type SceneWrite struct {
	Metadata    *NamedMetadata     `json:"metadata,omitempty"`
	Group       *ResourceReference `json:"group,omitempty"`
	Actions     []SceneLightAction `json:"actions,omitzero"`
	Palette     json.RawMessage    `json:"palette,omitempty"`
	Speed       *float64           `json:"speed,omitempty"`
	AutoDynamic *bool              `json:"auto_dynamic,omitempty"`
}

func (n *Scenes) Create(ctx context.Context, scene SceneWrite) (APIResponse[ResourceIdentifier], error) {
	var resp APIResponse[ResourceIdentifier]
	err := n.client.request(ctx, http.MethodPost, "scene", scene, &resp)
	return resp, err
}

func (n *Scenes) Update(ctx context.Context, id string, scene SceneWrite) (APIResponse[ResourceIdentifier], error) {
	var resp APIResponse[ResourceIdentifier]
	err := n.client.put(ctx, "scene/"+id, scene, &resp)
	return resp, err
}

func (n *Scenes) Delete(ctx context.Context, id string) (APIResponse[ResourceIdentifier], error) {
	var resp APIResponse[ResourceIdentifier]
	err := n.client.request(ctx, http.MethodDelete, "scene/"+id, nil, &resp)
	return resp, err
}

func (c *Client) SceneGroupLights(ctx context.Context, scope ResourceReference) ([]Light, error) {
	var group Group
	var err error
	switch scope.RType {
	case ResourceTypeRoom:
		group, err = c.Rooms.GetOne(ctx, scope.RID)
	case ResourceTypeZone:
		group, err = c.Zones.GetOne(ctx, scope.RID)
	default:
		return nil, fmt.Errorf("unsupported scene group %q", scope.RType)
	}
	if err != nil {
		return nil, err
	}
	lights, err := c.Lights.List(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(lights, func(l Light) bool { return !group.Contains(l) }), nil
}

func FindSceneLight(members []Light, target string) (Light, error) {
	for _, l := range members {
		if l.ID == target {
			return l, nil
		}
	}
	return matchName("light in scene group", members, target, Light.GetName)
}

func (l Light) SnapshotAction() SceneLightAction {
	action := map[string]any{"on": l.On}
	if l.Dimming != nil {
		action["dimming"] = DimmingState{Brightness: l.Dimming.Brightness}
	}
	if ct := l.ColorTemperature; ct != nil && ct.MirekValid && ct.Mirek != nil {
		action["color_temperature"] = ColorTemperatureState{Mirek: ct.Mirek}
	} else if l.Gradient != nil && len(l.Gradient.Points) >= 2 {
		action["gradient"] = l.Gradient
	} else if l.Color != nil && l.Color.XY != nil {
		action["color"] = ColorState{XY: l.Color.XY}
	}
	if l.EffectsV2 != nil && l.EffectsV2.Status.Effect != "" {
		action["effects_v2"] = map[string]any{"action": l.EffectsV2.Status}
	} else if l.Effects != nil && l.Effects.Status != "" {
		action["effects"] = EffectsState{Effect: l.Effects.Status}
	}
	return SceneLightAction{Target: ResourceReference{RID: l.ID, RType: ResourceTypeLight}, Action: action}
}

type SceneLightSettings struct {
	StateChange
	Effect string
}

func (s SceneLightSettings) Apply(l Light, action map[string]any) error {
	update, err := buildLightUpdate(s.StateChange)
	if err != nil {
		return err
	}
	if update.On != nil {
		action["on"] = update.On
	}
	if update.Dimming != nil {
		if !l.SupportsDimming() {
			return fmt.Errorf("%s does not support dimming", l.Name())
		}
		action["dimming"] = update.Dimming
	}
	if update.Color != nil || update.ColorTemperature != nil {
		delete(action, "gradient")
		delete(action, "effects")
		delete(action, "effects_v2")
		if update.Color != nil {
			if !l.SupportsColor() {
				return fmt.Errorf("%s does not support color", l.Name())
			}
			delete(action, "color_temperature")
			action["color"] = update.Color
		} else {
			if !l.SupportsTemperature() {
				return fmt.Errorf("%s does not support color temperature", l.Name())
			}
			m := *update.ColorTemperature.Mirek
			if r := l.ColorTemperature.MirekSchema; r != nil && (m < r.Minimum || m > r.Maximum) {
				return fmt.Errorf("temperature outside %s's supported range", l.Name())
			}
			delete(action, "color")
			action["color_temperature"] = update.ColorTemperature
		}
	}
	if update.Dynamics != nil {
		action["dynamics"] = update.Dynamics
	}
	if s.Effect != "" {
		if l.EffectsV2 != nil && slices.Contains(l.EffectsV2.Action.EffectValues, s.Effect) {
			delete(action, "effects")
			action["effects_v2"] = map[string]any{"action": map[string]string{"effect": s.Effect}}
		} else if l.Effects != nil && slices.Contains(l.Effects.EffectValues, s.Effect) {
			delete(action, "effects_v2")
			action["effects"] = EffectsState{Effect: s.Effect}
		} else {
			return fmt.Errorf("%s does not support effect %q", l.Name(), s.Effect)
		}
	}
	return nil
}
