package sqlite

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

type NPCAggroAnimation struct {
	Name     string
	Duration time.Duration
}

// Build 103 A01B50 resolves the first aggro state, then the subsequent
// state, then the default roar when neither key is set. The two Lua callers
// omit isFirst, so both request the first state.
func decodeNPCAggroAnimation(payload []byte) (NPCAggroAnimation, bool) {
	if len(payload) < 0x130 {
		return NPCAggroAnimation{}, false
	}
	stateOffset, durationOffset := 0x108, 0x118
	stateID := binary.LittleEndian.Uint32(payload[stateOffset:])
	if stateID == 0 {
		stateOffset, durationOffset = 0x11c, 0x12c
		stateID = binary.LittleEndian.Uint32(payload[stateOffset:])
	}
	if stateID == 0 {
		return NPCAggroAnimation{Name: "first_aggro_roar", Duration: 3 * time.Second}, true
	}
	duration := float64(math.Float32frombits(binary.LittleEndian.Uint32(payload[durationOffset:])))
	if math.IsNaN(duration) || math.IsInf(duration, 0) || duration < 0 || duration*float64(time.Second) >= math.MaxInt64 {
		return NPCAggroAnimation{}, false
	}
	for _, field := range bytes.Split(payload, []byte{0}) {
		name := string(field)
		if name != "" && strings.IndexFunc(name, isInvalidDeathStateRune) < 0 && hashID(name) == stateID {
			return NPCAggroAnimation{Name: name, Duration: time.Duration(duration * float64(time.Second))}, true
		}
	}
	return NPCAggroAnimation{}, false
}

func (e *Store) NPCAggroAnimations(ctx context.Context) (map[string]NPCAggroAnimation, error) {
	if e == nil || e.database == nil || ctx == nil {
		return nil, errors.New("aggro catalog unavailable")
	}
	rows, err := e.database.QueryContext(ctx, "SELECT noun_name, animation_name, duration_ns FROM npc_aggro_animation ORDER BY noun_name")
	if err != nil {
		return nil, fmt.Errorf("aggroQuery: %w", err)
	}
	defer rows.Close()
	animations := make(map[string]NPCAggroAnimation)
	for rows.Next() {
		var nounName string
		var animation NPCAggroAnimation
		err = rows.Scan(&nounName, &animation.Name, &animation.Duration)
		if err != nil {
			return nil, fmt.Errorf("aggroScan: %w", err)
		}
		animations[strings.ToLower(nounName)] = animation
	}
	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("aggroRows: %w", err)
	}
	return animations, nil
}
