package hue

import "context"

type Lights struct {
	resourceNamespace[Light]
}

func newLights(client *Client) *Lights {
	return &Lights{resourceNamespace[Light]{client: client, resourceType: "light"}}
}

func (n *Lights) Apply(ctx context.Context, id string, update LightUpdate) (APIResponse[ResourceIdentifier], error) {
	var resp APIResponse[ResourceIdentifier]
	err := n.client.put(ctx, "light/"+id, update, &resp)
	return resp, err
}

func (n *Lights) IsOn(ctx context.Context, id string) (bool, error) {
	light, err := n.GetOne(ctx, id)
	if err != nil {
		return false, err
	}
	return light.On.On, nil
}

// ListWithRooms lists lights with RoomName set to the room each light's
// device is assigned to.
func (n *Lights) ListWithRooms(ctx context.Context) ([]Light, error) {
	lights, err := n.List(ctx)
	if err != nil {
		return nil, err
	}
	if err := n.fillRooms(ctx, lights); err != nil {
		return nil, err
	}
	return lights, nil
}

func (n *Lights) GetWithRoom(ctx context.Context, target string) (Light, error) {
	var light Light
	var err error
	if isUUID(target) {
		light, err = n.GetOne(ctx, target)
	} else {
		light, err = n.FindByName(ctx, target)
	}
	if err != nil {
		return Light{}, err
	}
	lights := []Light{light}
	err = n.fillRooms(ctx, lights)
	return lights[0], err
}

func (n *Lights) fillRooms(ctx context.Context, lights []Light) error {
	if len(lights) == 0 {
		return nil
	}
	rooms, err := n.client.Rooms.List(ctx)
	if err != nil {
		return err
	}
	for i := range lights {
		for _, room := range rooms {
			if room.Contains(lights[i]) {
				lights[i].RoomName = room.Name()
				break
			}
		}
	}
	return nil
}

// SetEffect starts a light effect such as "candle" or "fire"; EffectNone
// stops it. Effects exist only on individual lights, not on grouped_light.
func (n *Lights) SetEffect(ctx context.Context, id, effect string) (APIResponse[ResourceIdentifier], error) {
	light, err := n.GetOne(ctx, id)
	if err != nil {
		return APIResponse[ResourceIdentifier]{}, err
	}
	var update LightUpdate
	if err := light.ApplyEffect(&update, NormalizeEffect(effect)); err != nil {
		return APIResponse[ResourceIdentifier]{}, err
	}
	return n.Apply(ctx, id, update)
}
