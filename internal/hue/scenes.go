package hue

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
)

type Scenes struct {
	resourceNamespace[Scene]
}

func newScenes(client *Client) *Scenes {
	return &Scenes{resourceNamespace[Scene]{client: client, resourceType: "scene"}}
}

func sceneGroup(s *Scene) (ResourceReference, *string) { return s.Group, &s.GroupName }

// ListWithGroupNames lists scenes with GroupName set to the room or zone each
// scene belongs to.
func (n *Scenes) ListWithGroupNames(ctx context.Context) ([]Scene, error) {
	return n.ListInGroup(ctx, "")
}

func (n *Scenes) ListInGroup(ctx context.Context, group string) ([]Scene, error) {
	return listWithGroupNames(ctx, n.resourceNamespace, sceneGroup, group, func(s *Scene, target string) { s.PickerTarget = target })
}

// FindByName accepts a plain scene name or a "<room or zone>/<scene>"
// qualified name.
func (n *Scenes) FindByName(ctx context.Context, name string) (Scene, error) {
	return findGrouped(ctx, n.resourceNamespace, name, sceneGroup)
}

func (n *Scenes) ResolveTarget(ctx context.Context, target string) (string, error) {
	if isUUID(target) {
		return target, nil
	}
	scene, err := n.FindByName(ctx, target)
	if err != nil {
		return "", err
	}
	return scene.ID, nil
}

func (n *Scenes) GetTarget(ctx context.Context, target string) (Scene, error) {
	if isUUID(target) {
		return n.GetOne(ctx, target)
	}
	return n.FindByName(ctx, target)
}

func (n *Scenes) GetWithGroupName(ctx context.Context, target string) (Scene, error) {
	return getWithGroupName(ctx, n.resourceNamespace, sceneGroup, target)
}

func (n *Scenes) Recall(ctx context.Context, id string, request SceneRecallRequest) (APIResponse[ResourceIdentifier], error) {
	var resp APIResponse[ResourceIdentifier]
	err := n.client.put(ctx, "scene/"+id, request, &resp)
	return resp, err
}

type SceneActivation struct {
	Brightness *float64
	Transition *float64 // seconds
	Dynamic    bool
}

func (n *Scenes) Activate(ctx context.Context, id string, activation SceneActivation) (APIResponse[ResourceIdentifier], error) {
	if activation.Brightness != nil && (*activation.Brightness < 0 || *activation.Brightness > 100) {
		return APIResponse[ResourceIdentifier]{}, fmt.Errorf("brightness must be between 0 and 100")
	}
	if activation.Transition != nil && *activation.Transition < 0 {
		return APIResponse[ResourceIdentifier]{}, fmt.Errorf("transition must not be negative")
	}
	action := SceneActionActive
	if activation.Dynamic {
		action = SceneActionDynamicPalette
	}

	recall := SceneRecall{Action: action}
	if activation.Transition != nil {
		ms := transitionToMilliseconds(*activation.Transition)
		recall.Duration = &ms
	}
	if activation.Brightness != nil {
		recall.Dimming = &DimmingState{Brightness: *activation.Brightness}
	}

	return n.Recall(ctx, id, SceneRecallRequest{Recall: recall})
}

// groupedResource is a resource that belongs to a room or zone and can be
// addressed as "<room or zone>/<name>".
type groupedResource interface {
	named
	QualifiedName() string
}

// groupSlot returns the room or zone a resource belongs to and where to
// store that group's name.
type groupSlot[T any] func(*T) (group ResourceReference, groupName *string)

func (c *Client) groupNames(ctx context.Context) (map[string]string, error) {
	names := map[string]string{}
	for _, groups := range []*groupNamespace{&c.Rooms.groupNamespace, &c.Zones.groupNamespace} {
		list, err := groups.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, g := range list {
			names[g.ID] = g.Name()
		}
	}
	return names, nil
}

func fillGroupNames[T any](ctx context.Context, c *Client, items []T, slot groupSlot[T]) (map[string]string, error) {
	names, err := c.groupNames(ctx)
	if err != nil {
		return nil, err
	}
	for i := range items {
		group, name := slot(&items[i])
		*name = names[group.RID]
	}
	return names, nil
}

func listWithGroupNames[T groupedResource](ctx context.Context, r resourceNamespace[T], slot groupSlot[T], group string, setTarget func(*T, string)) ([]T, error) {
	items, err := r.List(ctx)
	if err != nil {
		return nil, err
	}
	names, err := fillGroupNames(ctx, r.client, items, slot)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, item := range items {
		name, qualified := normalizeName(item.GetName()), normalizeName(item.QualifiedName())
		counts[name]++
		if name != qualified {
			counts[qualified]++
		}
	}
	for i, item := range items {
		setTarget(&items[i], pickerTarget(item.QualifiedName(), item.GetID(), counts))
	}
	if group == "" {
		return items, nil
	}
	group = strings.TrimSpace(group)
	matches := []string{}
	if _, ok := names[group]; ok {
		matches = append(matches, group)
	} else {
		for id, name := range names {
			if normalizeName(name) == normalizeName(group) {
				matches = append(matches, id)
			}
		}
	}
	switch len(matches) {
	case 0:
		known := slices.Sorted(maps.Values(names))
		return nil, newResourceNotFoundError("no room or zone named %q. Known: %s", group, strings.Join(known, ", "))
	case 1:
		return slices.DeleteFunc(items, func(item T) bool {
			group, _ := slot(&item)
			return group.RID != matches[0]
		}), nil
	default:
		slices.Sort(matches)
		return nil, &AmbiguousNameError{ResourceType: "room or zone", Name: group, Candidates: matches}
	}
}

func getWithGroupName[T groupedResource](ctx context.Context, r resourceNamespace[T], slot groupSlot[T], target string) (T, error) {
	var item T
	var err error
	if isUUID(target) {
		item, err = r.GetOne(ctx, target)
	} else {
		item, err = findGrouped(ctx, r, target, slot)
	}
	if err != nil {
		return item, err
	}
	scope, label := slot(&item)
	if *label != "" || scope.RID == "" {
		return item, nil
	}
	var group Group
	switch scope.RType {
	case ResourceTypeRoom:
		group, err = r.client.Rooms.GetOne(ctx, scope.RID)
	case ResourceTypeZone:
		group, err = r.client.Zones.GetOne(ctx, scope.RID)
	default:
		names, err := r.client.groupNames(ctx)
		*label = names[scope.RID]
		return item, err
	}
	var missing *ResourceNotFoundError
	var apiErr *APIError
	if errors.As(err, &missing) || errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
		return item, nil
	}
	*label = group.Name()
	return item, err
}

func findGrouped[T groupedResource](ctx context.Context, r resourceNamespace[T], name string, slot groupSlot[T]) (T, error) {
	var zero T
	items, err := r.List(ctx)
	if err != nil {
		return zero, err
	}
	item, plainErr := matchName(r.resourceType, items, name, T.GetName)
	if plainErr == nil && !strings.Contains(name, "/") {
		return item, nil
	}

	if _, err := fillGroupNames(ctx, r.client, items, slot); err != nil {
		return zero, err
	}
	return matchGrouped(r.resourceType, items, name, slot)
}

func matchGrouped[T groupedResource](kind string, items []T, name string, slot groupSlot[T]) (T, error) {
	wanted := normalizeName(name)
	var matches []T
	for _, item := range items {
		if normalizeName(item.GetName()) == wanted || normalizeName(item.QualifiedName()) == wanted {
			matches = append(matches, item)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) == 0 {
		return matchName(kind, items, name, T.QualifiedName)
	}
	var zero T
	ambiguous := &AmbiguousNameError{ResourceType: kind, Name: name}
	slices.SortFunc(matches, func(a, b T) int { return strings.Compare(a.GetID(), b.GetID()) })
	for _, item := range matches {
		id := item.GetID()
		if slices.Contains(ambiguous.Candidates, id) {
			continue
		}
		group, _ := slot(&item)
		ambiguous.Candidates = append(ambiguous.Candidates, id)
		ambiguous.Matches = append(ambiguous.Matches, Candidate{ID: id, Name: item.GetName(), Display: item.QualifiedName(), Group: &group})
	}
	if len(ambiguous.Candidates) == 1 {
		return matches[0], nil
	}
	return zero, ambiguous
}
