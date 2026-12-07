package gameplay

import (
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sporenet"
	"github.com/darkspinnet/darkspin/server/util"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type thornBarkReflection struct {
	sessionKey     string
	generation     uint64
	binding        game.GameplayBinding
	packet         raknet.Packet
	sourceObjectID uint32
	result         zoneability.AreaResult
	transition     campaignDamageTransition
}

// Retain connection identity and schedulers, never a request payload, response
// collector or command-scoped cancellation, for reactions on another peer.
func gameplaySchedulePacket(packet raknet.Packet) raknet.Packet {
	packet = packet.Autonomous()
	var address *net.UDPAddr
	if packet.Address != nil {
		endpoint := *packet.Address
		endpoint.IP = append(net.IP(nil), packet.Address.IP...)
		address = &endpoint
	}
	return raknet.Packet{
		Address: address, TransportGeneration: packet.TransportGeneration,
		Schedule: packet.Schedule, ScheduleFunc: packet.ScheduleFunc,
		ScheduleGroup: packet.ScheduleGroup, ScheduleGroupResult: packet.ScheduleGroupResult,
	}
}

func (e campaignNPCActionRuntime) applyEnemyAttackDamage(
	peerSession *gameplayPeerSession, generation uint64,
	plan zonenpc.AttackPlan, result zonenpc.AttackResult, timestamp uint64,
) ([][]byte, sporenet.PlayerStatDelta, thornBarkReflection, bool, error) {
	previousHitPoint := float32(0)
	if peerSession != nil {
		target, isFound := peerSession.campaignNPCTarget(generation, plan.TargetObjectID)
		if isFound && target.IsHero {
			previousHitPoint = target.HitPoint
		}
	}
	packets, statDelta, isApplied, err := e.applyEnemyDamage(
		peerSession, generation, plan, result, timestamp, false, false, false,
	)
	if err != nil {
		return nil, statDelta, thornBarkReflection{}, false, fmt.Errorf("attackDamage: %w", err)
	}
	if !isApplied || previousHitPoint <= 0 {
		return packets, statDelta, thornBarkReflection{}, isApplied, nil
	}
	target, isFound := peerSession.campaignNPCTarget(generation, plan.TargetObjectID)
	if !isFound || target.HitPoint <= 0 {
		return packets, statDelta, thornBarkReflection{}, true, nil
	}
	// Damage reactions may have changed the session or deployed a replacement.
	// Resolve it again and never let a replacement reflect the previous hit.
	targetSession, targetSessionKey := e.heroTargetSession(peerSession, target)
	if targetSession == nil {
		return packets, statDelta, thornBarkReflection{}, true, nil
	}
	acceptedDamage := max(float32(0), previousHitPoint-target.HitPoint)
	shockRuntime := campaignAbilityCommandRuntime{registry: e.registry, npc: e, now: e.now,
		modifierPool: e.modifierPool, effectPool: e.effectPool, logger: e.logger}
	shockRuntime.queueEquipmentShockLocked(targetSession, plan.SourceObjectID, plan.Profile.DescriptorMask,
		acceptedDamage, peerSession.zone.NPCRandom(), timestamp)
	reflection, err := targetSession.commitThornBarkReflection(plan, acceptedDamage, e.now())
	if err != nil {
		return nil, sporenet.PlayerStatDelta{}, thornBarkReflection{}, false,
			fmt.Errorf("thornBarkCommit: %w", err)
	}
	if targetSessionKey != "" {
		reflection.sessionKey = targetSessionKey
		e.registry.sessions[targetSessionKey] = *targetSession
	}
	return packets, statDelta, reflection, true, nil
}

func (e thornBarkReflection) isEmpty() bool {
	return e.result.Damage.ObjectID == 0
}

func (e *gameplayPeerSession) commitThornBarkReflection(
	plan zonenpc.AttackPlan, acceptedDamage float32, at time.Time,
) (thornBarkReflection, error) {
	if e == nil || e.zone == nil || e.deployedCreatureIndex >=
		uint32(len(e.binding.Creatures)) || acceptedDamage <= 0 ||
		plan.Profile.DescriptorMask&1 == 0 ||
		plan.TargetObjectID != e.deployedObjectID {
		return thornBarkReflection{}, nil
	}
	reflection := e.thornBarkReflectionFraction(at)
	if reflection <= 0 {
		return thornBarkReflection{}, nil
	}
	target, isFound := e.zone.NPCs().NPC(plan.SourceObjectID)
	if !isFound || target.IsDefeated || target.HitPoint <= 0 {
		return thornBarkReflection{}, nil
	}
	sourcePosition := game.Vec3(e.playerPosition)
	damage, err := e.zone.NPCs().Hit(zonenpc.HitRequest{
		SourceObjectID: e.deployedObjectID,
		TargetObjectID: plan.SourceObjectID,
		Damage:         acceptedDamage * reflection,
		SourcePosition: &sourcePosition,
		Metadata:       zonenpc.DamageMetadata{DamageSource: 0},
	})
	if err != nil {
		return thornBarkReflection{}, fmt.Errorf("damage: %w", err)
	}
	transition, err := e.applyCampaignDamageTransition(damage)
	if err != nil {
		return thornBarkReflection{}, fmt.Errorf("transition: %w", err)
	}
	return thornBarkReflection{
		generation: e.generation, binding: e.binding, packet: e.schedulePacket,
		sourceObjectID: e.deployedObjectID,
		result:         zoneability.AreaResult{Snapshot: target, Damage: damage},
		transition:     transition,
	}, nil
}

func (e gameplayPeerSession) thornBarkReflectionFraction(at time.Time) float32 {
	if e.deployedCreatureIndex >= uint32(len(e.binding.Creatures)) {
		return 0
	}
	creature := e.binding.Creatures[e.deployedCreatureIndex]
	passiveID := util.HashID("ThornBarkModifier")
	if creature.PassiveAbility != passiveID {
		if e.hasSoulLinkPassive(passiveID, at) {
			return 0.50
		}
		return 0
	}
	rank := game.GameplayAbilityRank(e.binding.Creatures[:], e.deployedCreatureIndex, 1)
	if e.isOverdriveActiveAt(at) {
		// Build 103 StartOverdrive replaces the deployed passive at rank 3.
		rank = 3
	}
	if rank == 1 {
		return creature.DamageReflection
	}
	return [...]float32{0.25, 1, 0.25}[min(rank, 4)-2]
}

func (e campaignNPCActionRuntime) publishThornBarkReflection(
	packet raknet.Packet, sessionKey string, generation uint64, timestamp uint64,
	binding game.GameplayBinding, reflection thornBarkReflection,
) ([][]byte, error) {
	if reflection.isEmpty() {
		return nil, nil
	}
	if e.registry == nil || e.projection.registry == nil || e.effectPool == nil {
		return nil, errors.New("thorn bark publication unavailable")
	}
	isRemote := reflection.sessionKey != ""
	if isRemote {
		sessionKey = reflection.sessionKey
		generation = reflection.generation
		binding = reflection.binding
		packet = reflection.packet
		packet.SourceTime = timestamp
	}
	runtime := campaignDamageRuntime{
		registry: e.registry, npc: e, projection: e.projection,
		effectPool: e.effectPool, logger: e.logger,
	}
	packets, err := runtime.publishAreaResults(
		packet, sessionKey, generation, reflection.sourceObjectID,
		timestamp, binding, []zoneability.AreaResult{reflection.result},
		[]campaignDamageTransition{reflection.transition}, nil, false,
	)
	if err != nil {
		return nil, fmt.Errorf("publish: %w", err)
	}
	if reflection.result.Damage.Damage > 0 {
		effect, effectErr := raknet.MarshalApplication(raknet.ServerEventMessage{
			Asset: util.HashID("thorns_target_effect.ServerEventDef"), ObjectID: reflection.result.Damage.ObjectID,
		})
		if effectErr != nil {
			if e.logger != nil {
				e.logger.Printf("Campaign Thorn Bark hit effect target=%d: %v", reflection.result.Damage.ObjectID, effectErr)
			}
		} else {
			packets = append(packets, effect)
		}
	}
	if isRemote {
		e.registry.mutex.Lock()
		targetSession, isFound := e.registry.sessions[sessionKey]
		if isFound && targetSession.generation == generation {
			// Shared reflection feedback belongs to the attacking NPC producer's
			// committed fanout, including delivery back to this remote hero.
			targetSession.queuePackets(mutationPrivateDamagePackets(packets))
			e.registry.sessions[sessionKey] = targetSession
		}
		e.registry.mutex.Unlock()
		return gameplayPeerPresentationPackets(packets), nil
	}
	return packets, nil
}
