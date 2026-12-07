package sqlite

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

type NPCIdleAnimation struct {
	PreAggroState     uint32
	PassiveEntryState uint32
}

func decodeNPCIdleAnimation(payload []byte) NPCIdleAnimation {
	if len(payload) < 0x134 {
		return NPCIdleAnimation{}
	}
	// Build 103 A01E00 and A01CD0 send the installed state IDs directly.
	// The IdleWithIntro behavior discards the duration returned by A01CD0.
	return NPCIdleAnimation{
		PreAggroState:     binary.LittleEndian.Uint32(payload[0x68:]),
		PassiveEntryState: binary.LittleEndian.Uint32(payload[0x130:]),
	}
}

func (e *Store) NPCIdleAnimations(ctx context.Context) (map[string]NPCIdleAnimation, error) {
	if e == nil || e.database == nil || ctx == nil {
		return nil, errors.New("idle catalog unavailable")
	}
	var isPresent bool
	err := e.database.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='npc_idle_animation')`).Scan(&isPresent)
	if err != nil {
		return nil, fmt.Errorf("idleTable: %w", err)
	}
	if !isPresent {
		return nil, nil
	}
	rows, err := e.database.QueryContext(ctx, `SELECT noun_name, pre_aggro_state, passive_entry_state FROM npc_idle_animation`)
	if err != nil {
		return nil, fmt.Errorf("idleQuery: %w", err)
	}
	defer rows.Close()
	animations := make(map[string]NPCIdleAnimation)
	for rows.Next() {
		var nounName string
		var animation NPCIdleAnimation
		err = rows.Scan(&nounName, &animation.PreAggroState, &animation.PassiveEntryState)
		if err != nil {
			return nil, fmt.Errorf("idleScan: %w", err)
		}
		animations[strings.ToLower(nounName)] = animation
	}
	err = rows.Err()
	if err != nil {
		return nil, fmt.Errorf("idleRows: %w", err)
	}
	return animations, nil
}
