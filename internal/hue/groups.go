package hue

import (
	"context"
	"fmt"
	"sync"
)

// groupNamespace is the shared behaviour of the room, zone, and bridge_home
// endpoints: light commands address the group's grouped_light service, so a
// group is switched in one bridge call instead of light by light.
type groupNamespace struct {
	resourceNamespace[Group]

	// groupedLightIDs caches group ID -> grouped_light ID. The mapping never
	// changes for a group, and skipping the lookup saves a round trip on
	// every command, which keybind-driven use notices.
	mu              sync.Mutex
	groupedLightIDs map[string]string
}

func newGroupNamespace(client *Client, resourceType ResourceType) groupNamespace {
	return groupNamespace{
		resourceNamespace: resourceNamespace[Group]{client: client, resourceType: string(resourceType)},
		groupedLightIDs:   map[string]string{},
	}
}

func (n *groupNamespace) List(ctx context.Context) ([]Group, error) {
	groups, err := n.resourceNamespace.List(ctx)
	if err != nil {
		return nil, err
	}
	n.remember(groups)
	return groups, nil
}

func (n *groupNamespace) FindByName(ctx context.Context, name string) (Group, error) {
	groups, err := n.List(ctx)
	if err != nil {
		return Group{}, err
	}
	return matchName(n.resourceType, groups, name, Group.GetName)
}

func (n *groupNamespace) ResolveTarget(ctx context.Context, target string) (string, error) {
	if isUUID(target) {
		return target, nil
	}
	group, err := n.FindByName(ctx, target)
	if err != nil {
		return "", err
	}
	return group.ID, nil
}

func (n *groupNamespace) remember(groups []Group) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, g := range groups {
		if id := g.groupedLightID(); id != "" {
			n.groupedLightIDs[g.ID] = id
		}
	}
}

// ListWithState lists groups with their aggregate grouped_light state and
// member lights filled in.
func (n *groupNamespace) ListWithState(ctx context.Context) ([]Group, error) {
	groups, err := n.List(ctx)
	if err != nil {
		return nil, err
	}
	if err := n.fillState(ctx, groups); err != nil {
		return nil, err
	}
	return groups, nil
}

func (n *groupNamespace) fillState(ctx context.Context, groups []Group) error {
	if len(groups) == 0 {
		return nil
	}
	var states APIResponse[GroupedLight]
	if err := n.client.get(ctx, "grouped_light", &states); err != nil {
		return err
	}
	stateByID := make(map[string]*GroupedLight, len(states.Data))
	for i := range states.Data {
		stateByID[states.Data[i].ID] = &states.Data[i]
	}

	lights, err := n.client.Lights.List(ctx)
	if err != nil {
		return err
	}

	for i := range groups {
		groups[i].State = stateByID[groups[i].groupedLightID()]
		for _, light := range lights {
			if n.resourceType == string(ResourceTypeBridgeHome) || groups[i].Contains(light) {
				groups[i].Lights = append(groups[i].Lights, light)
			}
		}
	}
	return nil
}

func (n *groupNamespace) GetWithState(ctx context.Context, target string) (Group, error) {
	var group Group
	var err error
	if isUUID(target) {
		group, err = n.GetOne(ctx, target)
	} else {
		group, err = n.FindByName(ctx, target)
	}
	if err != nil {
		return Group{}, err
	}
	groups := []Group{group}
	err = n.fillState(ctx, groups)
	return groups[0], err
}

func (n *groupNamespace) groupedLightID(ctx context.Context, id string) (string, error) {
	n.mu.Lock()
	cached, ok := n.groupedLightIDs[id]
	n.mu.Unlock()
	if ok {
		return cached, nil
	}

	group, err := n.GetOne(ctx, id)
	if err != nil {
		return "", err
	}
	n.remember([]Group{group})
	if groupedLightID := group.groupedLightID(); groupedLightID != "" {
		return groupedLightID, nil
	}
	return "", newResourceNotFoundError("%s %s has no grouped light service", n.resourceType, id)
}

func (n *groupNamespace) groupedLight(ctx context.Context, id string) (GroupedLight, error) {
	groupedLightID, err := n.groupedLightID(ctx, id)
	if err != nil {
		return GroupedLight{}, err
	}
	var resp APIResponse[GroupedLight]
	if err := n.client.get(ctx, "grouped_light/"+groupedLightID, &resp); err != nil {
		return GroupedLight{}, err
	}
	if len(resp.Data) == 0 {
		return GroupedLight{}, newResourceNotFoundError("no grouped light with ID %s", groupedLightID)
	}
	return resp.Data[0], nil
}

func (n *groupNamespace) Apply(ctx context.Context, id string, update LightUpdate) (APIResponse[ResourceIdentifier], error) {
	groupedLightID, err := n.groupedLightID(ctx, id)
	if err != nil {
		return APIResponse[ResourceIdentifier]{}, err
	}
	var resp APIResponse[ResourceIdentifier]
	err = n.client.put(ctx, "grouped_light/"+groupedLightID, update, &resp)
	return resp, err
}

func (n *groupNamespace) IsOn(ctx context.Context, id string) (bool, error) {
	groupedLight, err := n.groupedLight(ctx, id)
	if err != nil {
		return false, err
	}
	if groupedLight.On == nil {
		return false, fmt.Errorf("%s %s has unknown power state: %w", n.resourceType, id, ErrUnknownState)
	}
	return groupedLight.On.On, nil
}

type Rooms struct{ groupNamespace }

func newRooms(client *Client) *Rooms {
	return &Rooms{newGroupNamespace(client, ResourceTypeRoom)}
}

type Zones struct{ groupNamespace }

func newZones(client *Client) *Zones {
	return &Zones{newGroupNamespace(client, ResourceTypeZone)}
}

// Home is the bridge_home group, which spans every light on the bridge.
type Home struct{ groupNamespace }

func newHome(client *Client) *Home {
	return &Home{newGroupNamespace(client, ResourceTypeBridgeHome)}
}

// ID returns the ID of the single bridge_home resource every bridge has.
func (h *Home) ID(ctx context.Context) (string, error) {
	homes, err := h.List(ctx)
	if err != nil {
		return "", err
	}
	if len(homes) == 0 {
		return "", newResourceNotFoundError("bridge reports no bridge_home resource")
	}
	return homes[0].ID, nil
}

// ResolveTarget ignores its argument because there is only one home.
func (h *Home) ResolveTarget(ctx context.Context, _ string) (string, error) {
	return h.ID(ctx)
}

func (h *Home) GetState(ctx context.Context) (Group, error) {
	homes, err := h.List(ctx)
	if err != nil {
		return Group{}, err
	}
	if len(homes) == 0 {
		return Group{}, newResourceNotFoundError("bridge reports no bridge_home resource")
	}
	err = h.fillState(ctx, homes[:1])
	return homes[0], err
}
