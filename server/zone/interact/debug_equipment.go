//go:build scenario

package interact

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ScenarioEquipment returns the lowest available ID and total without advancing flight.
func (e *PickupRegistry) ScenarioEquipment(ctx context.Context, elapsed time.Duration) (Pickup, int, error) {
	var first Pickup
	if e == nil || ctx == nil {
		return first, 0, errors.New("equipment observation requires a registry and context")
	}
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for !e.mu.TryLock() {
		select {
		case <-ctx.Done():
			return first, 0, fmt.Errorf("equipmentLock: %w", ctx.Err())
		case <-ticker.C:
		}
	}
	defer e.mu.Unlock()
	count := 0
	for objectID, pickup := range e.pickups {
		if pickup.Kind != PickupEquipment || (pickup.ExpiresAt > 0 && elapsed >= pickup.ExpiresAt) || !e.set.IsAvailable(objectID) {
			continue
		}
		if count == 0 || objectID < first.ObjectID {
			first = pickup
		}
		count++
	}
	return first, count, nil
}
