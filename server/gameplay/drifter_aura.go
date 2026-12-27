package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneeffect "github.com/darkspinnet/darkspin/server/zone/effect"
	effectraknet "github.com/darkspinnet/darkspin/server/zone/effect/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

const drifterChild = "NocturnaSpecialDrift_HealthLeechModifier"
const drifterAuraEffect = "vampiric_aura_effect.ServerEventDef"

type drifterAuraMembership struct {
	plan           zonenpc.AttackPlan
	criticalRating float32
	nextTickAt     time.Time
	effects        *channelEffects
}

func (e gameplayPendingRuntime) syncDrifterAuraEffectLocked(world *zone.Zone, objectID uint32) error {
	for _, effects := range e.registry.channelEffects {
		if effects.isDrifterAura && effects.world == world && effects.slots[0].objectID == objectID {
			return nil
		}
	}
	effects, err := e.registry.publishNPCAttachmentLocked(world, e.effectPool, objectID, drifterAuraEffect)
	if err != nil {
		return fmt.Errorf("drifterAuraEffect: %w", err)
	}
	effects.isDrifterAura = true
	return nil
}

func (e *channelEffects) isDrifterAuraObsolete() bool {
	if !e.isDrifterAura {
		return false
	}
	if e.world.Context().Err() != nil {
		return true
	}
	source, isFound := e.world.NPCs().NPC(e.slots[0].objectID)
	return !isFound || !source.IsPublished || source.IsDefeated || source.HitPoint <= 0 || !zonenpc.HasDrifterAura(source.Plan)
}

func (e gameplayPendingRuntime) pollDrifterAuraLocked(member *gameplayPeerSession, timestamp uint64) ([][]byte, error) {
	at := e.now()
	sources := member.zone.NPCs().SelectedSnapshots(zonenpc.SelectDrifterAura)
	for _, source := range sources {
		err := e.syncDrifterAuraEffectLocked(member.zone, source.Plan.ObjectID)
		if err != nil && e.logger != nil {
			e.logger.Printf("Drift aura deferred object=%d: %v", source.Plan.ObjectID, err)
		}
	}
	memberships := make(map[uint32]*campaignNPCModifierRun)
	for _, run := range member.campaignNPCModifiers {
		if run.drifterAura != nil {
			memberships[run.record.TargetObjectID] = run
		}
	}
	if len(sources) == 0 && len(memberships) == 0 {
		return nil, nil
	}
	var packets [][]byte
	for _, target := range member.zone.LiveNPCTargets() {
		if target.UserID != member.binding.UserID || target.PeerGeneration != member.generation ||
			isDrifterTargetIntangible(*member, target, at) {
			continue
		}
		sampled, err := member.sampleNPCTarget(target, at)
		if err != nil {
			return packets, fmt.Errorf("drifterTargetPose: %w", err)
		}
		run := memberships[target.ObjectID]
		footprint := member.heroAuraFootprint()
		if !sampled.IsHero {
			actor, isFound := member.zone.Companion().Snapshot(sampled.ObjectID)
			if !isFound {
				continue
			}
			footprint = actor.ActorFootprint
		}
		selected := selectDrifterSource(sources, sampled, run, footprint)
		delete(memberships, target.ObjectID)
		if run != nil && run.record.SourceObjectID != selected.Plan.ObjectID {
			deleted, deleteErr := e.retireDrifterAuraLocked(member, run)
			if deleteErr != nil {
				return packets, fmt.Errorf("drifterExit: %w", deleteErr)
			}
			packets = append(packets, deleted...)
			run = nil
		}
		if selected.Plan.ObjectID == 0 {
			continue
		}
		if run == nil {
			var created []byte
			run, created, err = e.admitDrifterAuraLocked(member, selected, sampled, timestamp)
			if err != nil {
				return packets, fmt.Errorf("drifterEntry: %w", err)
			}
			packets = append(packets, created)
		}
		if at.Before(run.drifterAura.nextTickAt) {
			continue
		}
		run.drifterAura.nextTickAt = at.Add(run.drifterAura.plan.Profile.TickDuration)
		hitPackets, hitErr := e.commitDrifterAuraLocked(member, run.drifterAura, sampled, timestamp)
		if hitErr != nil {
			return packets, fmt.Errorf("drifterTick: %w", hitErr)
		}
		packets = append(packets, hitPackets...)
	}
	for _, run := range memberships {
		deleted, err := e.retireDrifterAuraLocked(member, run)
		if err != nil {
			return packets, fmt.Errorf("drifterUnavailable: %w", err)
		}
		packets = append(packets, deleted...)
	}
	return packets, nil
}

func isDrifterTargetIntangible(member gameplayPeerSession, target zone.NPCTarget, at time.Time) bool {
	if target.IsHero {
		return member.isHeroIntangible(at)
	}
	companion, isFound := member.zone.Companion().Snapshot(target.ObjectID)
	return isFound && companion.IsIntangible
}

func selectDrifterSource(sources []zonenpc.Snapshot, target zone.NPCTarget, run *campaignNPCModifierRun, footprint *game.NavigationFootprint) zonenpc.Snapshot {
	var selected zonenpc.Snapshot
	for _, source := range sources {
		profile := zonenpc.NocturnaSpecialDriftAuraProfile(source.Plan)
		if footprint.AuraDistance(source.Plan.Position, target.Position, 1) > profile.Radius {
			continue
		}
		// The child is Unique. An overlapping source does not replace a live
		// membership or its retained source snapshot.
		if run != nil && run.record.SourceObjectID == source.Plan.ObjectID {
			return source
		}
		if selected.Plan.ObjectID == 0 {
			selected = source
		}
	}
	return selected
}

func (e gameplayPendingRuntime) admitDrifterAuraLocked(member *gameplayPeerSession, source zonenpc.Snapshot,
	target zone.NPCTarget, timestamp uint64) (*campaignNPCModifierRun, []byte, error) {
	profile := zonenpc.NocturnaSpecialDriftAuraProfile(source.Plan)
	plan, err := zonenpc.PlanAreaAttackWithProfile(source, target.ObjectID, target.Position, profile)
	if err != nil {
		return nil, nil, fmt.Errorf("drifterPlan: %w", err)
	}
	run, err := newCampaignNPCModifierRun(e.modifierPool)
	if err != nil {
		return nil, nil, fmt.Errorf("drifterAllocate: %w", err)
	}
	rank := uint32(zonenpc.EffectivePassiveRank(source.Plan))
	run.record = zoneeffect.Modifier{InstanceID: run.instanceID, GUID: util.HashID(drifterChild),
		SourceObjectID: source.Plan.ObjectID, TargetObjectID: target.ObjectID,
		InitiatorObject: source.Plan.ObjectID, Rank: rank, Kind: zoneeffect.ModifierKindDebuff, IsIndefinite: true, StackCount: 1}
	run.drifterAura = &drifterAuraMembership{plan: plan, criticalRating: source.EffectiveCriticalRating()}
	packet, err := effectraknet.ModifierCreate(effectraknet.ModifierCreateRequest{
		SourceObjectID: source.Plan.ObjectID, TargetObjectID: target.ObjectID, ModifierID: run.record.GUID,
		InstanceID: run.instanceID, Rank: run.record.Rank, Timestamp: timestamp, IsIndefinite: true,
	})
	if err == nil {
		err = member.trackCampaignNPCModifier(run)
	}
	if err == nil {
		err = member.zone.Effect().Put(run.record)
	}
	if err != nil {
		member.untrackCampaignNPCModifier(run)
		isCreated, releaseErr := run.release(e.modifierPool)
		if isCreated {
			err = errors.Join(err, errors.New("unpublished drifter modifier marked created"))
		}
		return nil, nil, fmt.Errorf("drifterRegister: %w", errors.Join(err, releaseErr))
	}
	run.create()
	effects, effectErr := e.registry.allocateChannelEffectsLocked(member.zone, e.effectPool, []uint32{target.ObjectID})
	if effectErr == nil {
		slot := effects.Slots()[0]
		var effectPacket []byte
		effectPacket, effectErr = raknet.MarshalApplication(raknet.AttachedEffectMessage{
			ObjectID: target.ObjectID, Slot: slot.slot + 1, IsForceAttached: true,
			Asset: util.HashID(drifterAuraEffect), SecondaryObjectID: source.Plan.ObjectID,
		})
		if effectErr == nil {
			effectErr = e.registry.publishChannelEffectsLocked(effects, [][]byte{effectPacket})
		}
		if effectErr == nil {
			run.drifterAura.effects = effects
			member.queueChannelCreation(effects)
		} else {
			effects.Retire()
		}
	}
	if effectErr != nil && e.logger != nil {
		e.logger.Printf("Drifter aura effect omitted target=%d: %v", target.ObjectID, effectErr)
	}
	return run, packet, nil
}

func (e gameplayPendingRuntime) retireDrifterAuraLocked(member *gameplayPeerSession, run *campaignNPCModifierRun) ([][]byte, error) {
	packet, err := effectraknet.ModifierDelete(run.record.TargetObjectID, run.instanceID)
	if err != nil {
		return nil, fmt.Errorf("drifterDelete: %w", err)
	}
	member.untrackCampaignNPCModifier(run)
	member.zone.Effect().Remove(run.instanceID)
	isCreated, err := run.release(e.modifierPool)
	if err != nil {
		return nil, fmt.Errorf("drifterRelease: %w", err)
	}
	if !isCreated {
		return nil, nil
	}
	return [][]byte{packet}, nil
}

func (e gameplayPendingRuntime) commitDrifterAuraLocked(member *gameplayPeerSession, aura *drifterAuraMembership,
	target zone.NPCTarget, timestamp uint64) ([][]byte, error) {
	runtime := e.damage.npc
	result, err := zonenpc.CommitAttack(member.zone.NPCRandom(), aura.plan, aura.criticalRating, runtime.program.Critical)
	if err != nil {
		return nil, fmt.Errorf("drifterDamageRoll: %w", err)
	}
	packets, stats, isApplied, err := runtime.applyEnemyDamage(member, member.generation, aura.plan, result, timestamp, false, false, false)
	if err != nil {
		return packets, fmt.Errorf("drifterDamage: %w", err)
	}
	member.queueStatDelta(stats)
	if !isApplied {
		return packets, nil
	}
	healing := drifterAcceptedDamage(member.zone, target) * aura.plan.Profile.LifeSteal
	healPackets, err := healDrifter(member.zone, aura.plan.SourceObjectID, healing)
	if err != nil {
		return packets, fmt.Errorf("drifterHeal: %w", err)
	}
	return append(packets, healPackets...), nil
}

func drifterAcceptedDamage(world *zone.Zone, previous zone.NPCTarget) float32 {
	current, isFound := world.NPCTarget(previous.ObjectID)
	if !isFound {
		return previous.HitPoint
	}
	return max(0, previous.HitPoint-current.HitPoint)
}

func healDrifter(world *zone.Zone, objectID uint32, healing float32) ([][]byte, error) {
	if healing <= 0 {
		return nil, nil
	}
	healed, amount, err := world.NPCs().Heal(objectID, healing)
	if err != nil {
		return nil, fmt.Errorf("drifterLifesteal: %w", err)
	}
	if amount <= 0 {
		return nil, nil
	}
	healPackets, err := npcraknet.HealDelta(objectID, healed, amount)
	if err != nil {
		return nil, fmt.Errorf("drifterHealPackets: %w", err)
	}
	return healPackets, nil
}
