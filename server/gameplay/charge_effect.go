package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/zone"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const chargeEffectPoll = 100 * time.Millisecond

// The registry mutex owns this exact charge's attachment and timer. The
// independent observer also retires it when pursuit ends without an arrival.
type campaignChargeEffect struct {
	schedule            campaignChargeSchedule
	world               *zone.Zone
	transportGeneration uint64
	effects             *channelEffects
	deadline            time.Time
	cancel              func()
	timerRevision       uint64
	isEnded             bool
}

type campaignChargeEffectTick struct {
	run      *campaignChargeEffect
	revision uint64
}

func (e campaignChargeEffectTick) produce() {
	e.run.observe(e.revision)
}

func (e campaignChargeSchedule) startEffect() (*campaignChargeEffect, error) {
	effectName := e.plan.Profile.TrailEffectName
	duration := e.plan.Profile.HitDelay + e.plan.Profile.ReleaseDelay + e.plan.Profile.EndAnimationDelay
	switch e.plan.Profile.AbilityName {
	case "CryosBasicCharge":
	case "ScaldronBasicMonk_Firebomb":
		// Build-103 chunk 917 attaches the countdown shader to the caster,
		// retaining it through the fuse until the caster explodes/deletes.
		effectName = e.plan.Profile.TargetEffectName
		duration = e.plan.Profile.EmergeDelay + e.plan.Profile.HitDelay
	default:
		return nil, nil
	}
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	member, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !isFound || member.zone == nil || !member.isCampaignNPCSourceGenerationActive(
		e.generation, e.objectID, e.plan.ActionGeneration,
	) {
		return nil, errors.New("charge effect source unavailable")
	}
	if e.runtime.timer == nil {
		return nil, errors.New("charge effect timer unavailable")
	}
	effects, err := e.runtime.registry.allocateChannelEffectsLocked(member.zone, e.runtime.effectPool, []uint32{e.objectID})
	if err != nil {
		return nil, fmt.Errorf("chargeEffectSlot: %w", err)
	}
	// Bound abandoned work by its authored presentation window. Charge arrival
	// replaces this with the exact outro deadline; Firebomb retains its fuse.
	run := &campaignChargeEffect{schedule: e, world: member.zone, transportGeneration: member.transportGeneration, effects: effects,
		deadline: e.runtime.now().Add(duration)}
	slots := effects.Slots()
	packet, err := npcraknet.ForcedMovementEffect(e.objectID, slots[0].slot, effectName, false)
	if err != nil {
		run.stopLocked()
		return nil, fmt.Errorf("chargeEffectMarshal: %w", err)
	}
	err = run.scheduleLocked()
	if err != nil {
		run.stopLocked()
		return nil, fmt.Errorf("chargeEffectObserve: %w", err)
	}
	err = e.runtime.registry.publishChannelEffectsLocked(effects, [][]byte{packet})
	if err != nil {
		run.stopLocked()
		return nil, fmt.Errorf("chargeEffectPublish: %w", err)
	}
	return run, nil
}

func (e *campaignChargeEffect) scheduleLocked() error {
	delay := min(chargeEffectPoll, max(time.Duration(0), e.deadline.Sub(e.schedule.runtime.now())))
	e.timerRevision++
	tick := campaignChargeEffectTick{run: e, revision: e.timerRevision}
	cancel, err := e.schedule.runtime.timer.Schedule(delay, tick.produce)
	if err != nil {
		if cancel != nil {
			cancel()
		}
		return fmt.Errorf("chargeEffectTimer: %w", err)
	}
	if cancel == nil {
		return errors.New("charge effect cancellation unavailable")
	}
	e.cancel = cancel
	return nil
}

func (e *campaignChargeEffect) observe(revision uint64) {
	runtime := e.schedule.runtime
	runtime.registry.mutex.Lock()
	defer runtime.registry.mutex.Unlock()
	if e.isEnded || e.timerRevision != revision {
		return
	}
	e.cancel = nil
	member, isFound := runtime.registry.sessions[e.schedule.sessionKey]
	now := runtime.now()
	if runtime.registry.isClosed || !now.Before(e.deadline) || !isFound || member.zone != e.world || member.transportGeneration != e.transportGeneration ||
		!member.isCampaignNPCSourceGenerationActive(e.schedule.generation, e.schedule.objectID, e.schedule.plan.ActionGeneration) ||
		!member.isCampaignNPCActionActiveAt(e.schedule.generation, e.schedule.objectID, now) {
		e.stopLocked()
		return
	}
	err := e.scheduleLocked()
	if err != nil {
		e.stopLocked()
		if runtime.logger != nil {
			runtime.logger.Printf("NPC charge effect observer stopped source=%d: %v", e.schedule.objectID, err)
		}
	}
}

func (e *campaignChargeEffect) stopLocked() {
	if e.isEnded {
		return
	}
	e.isEnded = true
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.effects.Retire()
	e.schedule.runtime.registry.commitChannelRemovalsLocked()
}

func (e *campaignChargeEffect) stop() {
	if e == nil {
		return
	}
	e.schedule.runtime.registry.mutex.Lock()
	e.stopLocked()
	e.schedule.runtime.registry.mutex.Unlock()
}

func (e *campaignChargeEffect) finishAfter(delay time.Duration) {
	if e == nil {
		return
	}
	e.schedule.runtime.registry.mutex.Lock()
	defer e.schedule.runtime.registry.mutex.Unlock()
	if e.isEnded {
		return
	}
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.deadline = e.schedule.runtime.now().Add(max(time.Duration(0), delay))
	err := e.scheduleLocked()
	if err != nil {
		e.stopLocked()
		if e.schedule.runtime.logger != nil {
			e.schedule.runtime.logger.Printf("NPC charge effect end observer stopped source=%d: %v", e.schedule.objectID, err)
		}
	}
}
