package companion

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	zonehorde "github.com/darkspinnet/darkspin/server/zone/horde"
)

// ConfigureNavigation shares the selected zone's collision lifetime. Walking
// actors cache their footprint layer; explicit flying and forced paths opt out.
func (e *Session) ConfigureNavigation(mesh *navigation.Mesh) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.navigationMesh = mesh
	for objectID, actor := range e.actors {
		e.actors[objectID] = e.configureActorNavigation(actor)
	}
}

func (e *Session) configureActorNavigation(actor Actor) Actor {
	actor.navigationMesh = e.navigationMesh
	if e.navigationMesh == nil {
		return actor
	}
	if actor.Navigation.IsPresent {
		layer, isFound := e.navigationMesh.LayerInfo(actor.Navigation.PlanLayer)
		if isFound && layer.PlanLayer == actor.Navigation.PlanLayer {
			return actor
		}
		actor.Navigation = navigation.ActorNavigation{}
	}
	radius := max(float32(.1), actor.ActorFootprintRadius())
	layer, isFound := e.navigationMesh.SelectFootprintLayer(radius)
	if !isFound {
		// Stationary and explicitly flying actors need no walking layer.
		// Keep their registration unchanged; walkingPaths rejects unavailable
		// ground navigation instead of inventing a straight movement fallback.
		return actor
	}
	actor.Navigation = navigation.ActorNavigation{Radius: radius, PlanLayer: layer, IsPresent: true}
	return actor
}

func (e *Session) walkingPaths(actor Actor, destination game.Vec3) ([]game.Vec3, game.Vec3, error) {
	if e.navigationMesh == nil {
		return nil, destination, nil
	}
	if !actor.Navigation.IsPresent {
		return nil, game.Vec3{}, errors.New("companion navigation unavailable")
	}
	path, err := e.navigationMesh.CreatePath(navigation.Vec3(actor.Position), navigation.Vec3(destination), navigation.PathOptions{
		ProjectionOptions:  navigation.ProjectionOptions{PlanLayer: actor.Navigation.PlanLayer, MaxDistance: 3},
		MaxVisitedPolygon:  2048,
		IsTraversalAllowed: true,
	})
	if err != nil {
		return nil, game.Vec3{}, fmt.Errorf("companionPath: %w", err)
	}
	points := make([]game.Vec3, 0, len(path.Points)+1)
	points = append(points, actor.Position)
	for _, point := range path.Points {
		position := game.Vec3(point)
		if position != points[len(points)-1] {
			points = append(points, position)
		}
	}
	if len(points) > 1 && !e.navigationMesh.IsSegmentClear(navigation.Vec3(points[0]), navigation.Vec3(points[1]), actor.Navigation.PlanLayer) {
		traversal := e.navigationMesh.TraversalSegment(navigation.Vec3(points[0]), navigation.Vec3(points[1]))
		if !traversal.IsEnabled {
			return nil, game.Vec3{}, errors.New("companion path start obstructed")
		}
	}
	return points, game.Vec3(path.Goal.Position), nil
}

func walkingDistance(points []game.Vec3, meshes ...*navigation.Mesh) float32 {
	distance := float32(0)
	for index := 1; index < len(points); index++ {
		if len(meshes) != 0 && meshes[0].TraversalSegment(navigation.Vec3(points[index-1]), navigation.Vec3(points[index])).MarkerID != 0 {
			continue
		}
		distance += points[index].Sub(points[index-1]).Length()
	}
	return distance
}

// Let native ground navigation approach the authored source while the server
// retains the full route and selected target. A jump is published separately.
func gateWaypointForPaths(points []game.Vec3, mesh *navigation.Mesh) (game.Vec3, bool) {
	for index := 1; index < len(points); index++ {
		traversal := mesh.TraversalSegment(navigation.Vec3(points[index-1]), navigation.Vec3(points[index]))
		if traversal.MarkerID != 0 {
			return points[index-1], true
		}
	}
	return game.Vec3{}, false
}

// NavigationDestination retains the accepted full goal after an inward jump;
// presentation may resume ordinary native navigation once the pose is restored.
func (e Actor) NavigationDestination() (game.Vec3, bool) {
	if e.PursuitObjectID != 0 {
		return e.PursuitPosition, true
	}
	if e.IsFollowing {
		return e.followPlan.Destination, true
	}
	return game.Vec3{}, false
}

func walkingFraction(start, deadline, at time.Time) float32 {
	if !at.After(start) {
		return 0
	}
	if !at.Before(deadline) {
		return 1
	}
	return float32(float64(at.Sub(start)) / float64(deadline.Sub(start)))
}

// Only already admitted terrain segments are sampled here. Each sample also
// checks the current shared collision overlay before accepting travel.
type walkingSample struct {
	traversals []navigation.Traversal
	position   game.Vec3
	nextIndex  int
	isBlocked  bool
}

func (e Actor) walkingPosition(points []game.Vec3, fraction float32) walkingSample {
	remaining := walkingDistance(points, e.navigationMesh) * fraction
	position := points[0]
	for index := 1; index < len(points); index++ {
		traversal := e.navigationMesh.TraversalSegment(navigation.Vec3(position), navigation.Vec3(points[index]))
		if traversal.MarkerID != 0 {
			if !traversal.IsEnabled || traversal.MarkerID == e.hordeGateContactMarkerID &&
				e.navigationMesh.IsInsideTraversal(traversal.MarkerID, navigation.Vec3(points[0])) {
				return walkingSample{position: position, nextIndex: index, isBlocked: true}
			}
			return e.sampleTraversal(traversal, position, index+1, false)
		}
		delta := points[index].Sub(position)
		length := delta.Length()
		next := points[index]
		if length > remaining && length > 0 {
			next = position.Add(delta.Scale(remaining / length))
		}
		traversal = e.navigationMesh.TraverseSegment(navigation.Vec3(position), navigation.Vec3(next))
		if traversal.MarkerID != 0 {
			if !e.navigationMesh.IsSegmentClear(navigation.Vec3(position), traversal.Source, e.Navigation.PlanLayer) {
				return walkingSample{position: position, nextIndex: index, isBlocked: true}
			}
			for linkIndex := index; linkIndex < len(points); linkIndex++ {
				planned := e.navigationMesh.TraversalSegment(navigation.Vec3(points[linkIndex-1]), navigation.Vec3(points[linkIndex]))
				if planned.MarkerID == traversal.MarkerID {
					return e.sampleTraversal(traversal, position, linkIndex+1, false)
				}
			}
			return e.sampleTraversal(traversal, position, len(points), true)
		}
		if e.navigationMesh != nil && !e.navigationMesh.IsSegmentClear(navigation.Vec3(position), navigation.Vec3(next), e.Navigation.PlanLayer) {
			return walkingSample{position: position, nextIndex: index, isBlocked: true}
		}
		if length >= remaining {
			return walkingSample{position: next, nextIndex: index}
		}
		remaining -= length
		position = next
	}
	return walkingSample{position: position, nextIndex: len(points)}
}

func (e Actor) sampleTraversal(traversal navigation.Traversal, previous game.Vec3, nextIndex int, isBlocked bool) walkingSample {
	position := game.Vec3(traversal.Destination)
	if traversal.IsHordeGate {
		landing, isCapped := zonehorde.GateDisplacement(game.Vec3(traversal.Source), position)
		if isCapped {
			projection, err := e.navigationMesh.ProjectNearest(navigation.Vec3(landing), e.Navigation.PlanLayer)
			if err != nil {
				if !errors.Is(err, navigation.ErrProjectionUnavailable) && !errors.Is(err, navigation.ErrProjectionObstructed) {
					log.Printf("companion horde gate projection object=%d marker=%d: %v", e.ObjectID, traversal.MarkerID, err)
				}
				position = previous
			} else {
				position = game.Vec3(projection.Position)
			}
			// The cached leg after the authored endpoint is invalid from the
			// capped landing. Let normal follow or pursuit select a new route.
			isBlocked = true
			traversal.Destination = navigation.Vec3(position)
		}
	}
	return walkingSample{position: position, nextIndex: nextIndex,
		isBlocked: isBlocked, traversals: []navigation.Traversal{traversal}}
}

func remainingWalkingPaths(points []game.Vec3, position game.Vec3, index int) []game.Vec3 {
	remainingPoints := make([]game.Vec3, 0, len(points)-index+1)
	remainingPoints = append(remainingPoints, position)
	for _, point := range points[index:] {
		if point != remainingPoints[len(remainingPoints)-1] {
			remainingPoints = append(remainingPoints, point)
		}
	}
	return remainingPoints
}

func (e *Session) refreshWalkingPathsLocked(actor Actor, at time.Time) Actor {
	if len(actor.followPaths) != 0 && actor.IsFollowing && at.After(actor.followStartedAt) {
		sample := actor.walkingPosition(actor.followPaths, walkingFraction(actor.followStartedAt, actor.followDeadline, at))
		actor.Position = sample.position
		e.recordNavigationTraversals(&actor, sample.traversals)
		actor.followPaths = remainingWalkingPaths(actor.followPaths, sample.position, sample.nextIndex)
		actor.followPlan.Position = sample.position
		actor.followPlan.Waypoint, actor.followPlan.IsWaypointKnown = gateWaypointForPaths(actor.followPaths, e.navigationMesh)
		actor.followStartedAt = at
		if sample.isBlocked {
			actor.followPaths = nil
			actor.followPlan.Destination = sample.position
			actor.followDeadline = at
			e.motionRevision++
		}
		actor.followPlan.TravelDuration = max(time.Duration(0), actor.followDeadline.Sub(at))
		actor.followPlan.Deadline = actor.followDeadline
	}
	if len(actor.pursuitPaths) != 0 && actor.PursuitObjectID != 0 && at.After(actor.pursuitStartedAt) {
		sample := actor.walkingPosition(actor.pursuitPaths, walkingFraction(actor.pursuitStartedAt, actor.pursuitDeadline, at))
		actor.Position = sample.position
		e.recordNavigationTraversals(&actor, sample.traversals)
		actor.pursuitPaths = remainingWalkingPaths(actor.pursuitPaths, sample.position, sample.nextIndex)
		actor.pursuitSource = sample.position
		actor.pursuitStartedAt = at
		if sample.isBlocked {
			actor.pursuitPaths = nil
			actor.PursuitPosition = sample.position
			actor.pursuitDeadline = at
			e.motionRevision++
		}
	}
	return actor
}

type NavigationTeleport struct {
	ObjectID    uint32
	MarkerID    uint32
	Source      game.Vec3
	Position    game.Vec3
	IsHordeGate bool
}

// ResolveSageGateContacts catches stationary Dendrones missed by path sampling.
func (e *Session) ResolveSageGateContacts(ownerObjectID uint32, at time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.navigationMesh == nil {
		return
	}
	for objectID, actor := range e.actors {
		if !actor.IsSageCompanion || actor.OwnerObjectID != ownerObjectID || actor.HitPoint <= 0 ||
			actor.IsAbilityControlled || actor.IsStationary || actor.isForcedPursuit ||
			actor.isForcedJumpActive(at) || actor.IsCinematicImmobilized(at) || at.Before(actor.SpawnMovementEndsAt) {
			continue
		}
		actor = e.refreshMovementModifiersLocked(actor, at)
		e.actors[objectID] = actor
		gate := e.navigationMesh.HordeGateContact(navigation.Vec3(actor.Position), actor.Navigation)
		if gate.MarkerID == 0 || gate.MarkerID == actor.hordeGateContactMarkerID {
			continue
		}
		sample := actor.sampleTraversal(gate, actor.Position, 0, true)
		if sample.position == actor.Position {
			continue
		}
		landing := e.navigationMesh.HordeGateContact(navigation.Vec3(sample.position), actor.Navigation)
		if landing.MarkerID != 0 {
			continue
		}
		actor.Position = sample.position
		actor.clearFollow()
		actor.clearPursuit()
		actor.FollowRevision = e.nextFollowRevision()
		e.motionRevision++
		e.recordNavigationTraversals(&actor, sample.traversals)
		e.actors[objectID] = actor
	}
}

func (e *Session) DrainNavigationTeleports() []NavigationTeleport {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	teleports := e.navigationTeleports
	e.navigationTeleports = nil
	return teleports
}

func (e *Session) recordNavigationTraversals(actor *Actor, traversals []navigation.Traversal) {
	for _, traversal := range traversals {
		if traversal.IsHordeGate {
			actor.hordeGateContactMarkerID = traversal.MarkerID
		}
		e.navigationTeleports = append(e.navigationTeleports, NavigationTeleport{
			ObjectID: actor.ObjectID, MarkerID: traversal.MarkerID,
			Source: game.Vec3(traversal.Source), Position: game.Vec3(traversal.Destination),
			IsHordeGate: traversal.IsHordeGate,
		})
	}
	if !e.navigationMesh.IsInsideTraversal(actor.hordeGateContactMarkerID, navigation.Vec3(actor.Position)) {
		actor.hordeGateContactMarkerID = 0
	}
}
