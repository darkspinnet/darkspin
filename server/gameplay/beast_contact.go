package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

// Build 103 chunk 78 shares hitObjects between the moving trigger and arrival.
type beastChargeSweep struct {
	previous game.Vec3
	hitIDs   map[uint32]bool
}

type beastChargeImpact struct {
	effectName string
	position   game.Vec3
	facing     game.Vec3
}

func newBeastChargeImpact(effectName string, position, start, destination game.Vec3) beastChargeImpact {
	facing := destination.Sub(start)
	if distance := facing.Length(); distance > 0 {
		facing = facing.Scale(1 / distance)
	}
	return beastChargeImpact{effectName: effectName, position: position, facing: facing}
}

func (e beastChargeImpact) marshal(_ zoneability.AreaResult) ([]byte, error) {
	return npcraknet.DirectedPositionedEffect(e.effectName, e.position, e.facing)
}

func newBeastChargeSweep(start game.Vec3) *beastChargeSweep {
	return &beastChargeSweep{previous: start, hitIDs: make(map[uint32]bool)}
}

func (e *beastChargeSweep) contacts(targets zoneability.TargetReader, end game.Vec3, radius float32) []zonenpc.Snapshot {
	var contacts []zonenpc.Snapshot
	path := end.Sub(e.previous)
	for _, target := range nearbyTargets(targets, e.previous, path.Length()+radius) {
		id := target.Plan.ObjectID
		if e.hitIDs[id] || !zoneability.IsHostileTarget(target) ||
			chargeSegmentDistance(e.previous, end, target.Plan.Position) > radius+target.Plan.NPCProfile.FootprintRadius {
			continue
		}
		e.hitIDs[id] = true
		contacts = append(contacts, target)
	}
	e.previous = end
	return contacts
}

// Build 103 chunk 574 predicts relax a quarter of its duration before
// arrival. Beast Charge alone spends another 100 ms in its hit callback.
func preparePredictedCharge(definition *sim.AbilityDefinition, relax, travel time.Duration) (time.Duration, bool) {
	if definition.Name != "BeastCharge" && definition.Name != "BioRandom2" {
		return 0, false
	}
	definition.HitDelay = 0
	definition.ReleaseDelay = 0
	if definition.Name == "BeastCharge" {
		definition.ReleaseDelay = 100 * time.Millisecond
	}
	delay := max(0, travel-relax/4)
	if delay == 0 && definition.OutAnimationName != "" {
		// A zero-delay end packet can arrive before the loop and leave it playing.
		definition.AnimationName = definition.OutAnimationName
	}
	return delay, true
}

type arenaBeastChargeStep struct {
	run      *arenaHeroChargeRun
	delay    time.Duration
	position raknet.Vector3
}

func (e *arenaHeroChargeRun) appendBeastSteps(producers []raknet.ScheduledPacketProducer) []raknet.ScheduledPacketProducer {
	start := game.Vec3(e.start)
	delta := game.Vec3(e.destination).Sub(start)
	const interval = 50 * time.Millisecond
	for delay := interval; delay < e.impactDelay; delay += interval {
		fraction := float32(delay) / float32(e.impactDelay)
		step := arenaBeastChargeStep{run: e, delay: delay, position: raknet.Vector3(start.Add(delta.Scale(fraction)))}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: delay, Produce: step.produce})
	}
	return producers
}

func (e arenaBeastChargeStep) produce() ([][]byte, error) {
	e.run.runtime.registry.mutex.Lock()
	source, isCurrent := e.run.currentLocked()
	if !isCurrent || e.run.isImpacted {
		e.run.runtime.registry.mutex.Unlock()
		return nil, nil
	}
	packets, err := e.run.contactLocked(source, nil, e.position, e.delay)
	if err != nil {
		return nil, fmt.Errorf("arenaBeastContact: %w", err)
	}
	return packets, nil
}

type beastChargeStep struct {
	schedule heroChargeSchedule
	elapsed  time.Duration
	isPet    bool
}

func (e heroChargeSchedule) appendBeastChargeSteps(producers []raknet.ScheduledPacketProducer) []raknet.ScheduledPacketProducer {
	const interval = 50 * time.Millisecond
	for delay := interval; delay < e.impactDelay; delay += interval {
		step := beastChargeStep{schedule: e, elapsed: delay}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: delay, Produce: step.produce})
	}
	for elapsed := time.Duration(0); elapsed < e.petPursuit.TravelDuration; {
		delay := min(elapsed+interval, e.petPursuit.TravelDuration)
		elapsed = delay
		step := beastChargeStep{schedule: e, elapsed: delay, isPet: true}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: delay, Produce: step.produce})
	}
	return producers
}

func (e beastChargeStep) produce() ([][]byte, error) {
	cast := e.schedule
	registry := cast.runtime.registry
	registry.mutex.Lock()
	member, isFound := registry.sessions[cast.sessionKey]
	sourceID, sweep := cast.sourceObjectID, cast.heroSweep
	asset := cast.definition.HitEffectName
	var position game.Vec3
	if e.isPet {
		if !cast.isPetCurrent(member, isFound) {
			registry.mutex.Unlock()
			return nil, nil
		}
		sourceID, sweep = cast.petPursuit.ObjectID, cast.petSweep
		pet, isPresent := member.zone.Companion().Snapshot(sourceID)
		if !isPresent {
			registry.mutex.Unlock()
			return nil, nil
		}
		position = pet.PositionAt(cast.runtime.now())
	} else {
		if !cast.isCurrent(member, isFound) || member.zone != cast.run.zone || member.isZoneTerminal() ||
			member.deployedObjectID != sourceID || member.deployedHitPoint() <= 0 {
			registry.mutex.Unlock()
			return nil, nil
		}
		start := game.Vec3(cast.startPosition)
		fraction := float32(e.elapsed) / float32(cast.impactDelay)
		position = start.Add(game.Vec3(cast.destination).Sub(start).Scale(fraction))
	}
	results, transitions, pushes, err := cast.commitBeastPassThrough(&member, sweep, sourceID, position, e.elapsed)
	registry.sessions[cast.sessionKey] = member
	registry.mutex.Unlock()
	if err != nil {
		return nil, fmt.Errorf("chargeContact: %w", err)
	}
	if len(results) == 0 {
		return nil, nil
	}
	impact := campaignPointBlankImpact{assetName: asset, attackerID: sourceID, source: raknet.Vector3(position)}
	effect := impact.marshal
	if !e.isPet && asset != "" {
		presentation := newBeastChargeImpact(asset, position, game.Vec3(cast.startPosition), game.Vec3(cast.destination))
		effect = presentation.marshal
	}
	packets, err := cast.runtime.damage.publishAreaResults(cast.packet, cast.sessionKey, cast.generation,
		sourceID, cast.packet.SourceTime+uint64(e.elapsed/time.Millisecond), cast.binding, results, transitions, effect, true)
	if err != nil {
		return nil, fmt.Errorf("chargePublish: %w", err)
	}
	return append(packets, pushes...), nil
}
