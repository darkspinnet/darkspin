package gameplay

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	actionraknet "github.com/darkspinnet/darkspin/server/zone/action/raknet103"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	objectraknet "github.com/darkspinnet/darkspin/server/zone/object/raknet103"
)

const securitySwitchHitDelay = 400 * time.Millisecond
const securitySwitchReleaseDelay = time.Second

type campaignSecuritySwitchRun struct {
	mutex              sync.Mutex
	runtime            campaignInteractionRuntime
	world              *zone.Zone
	release            *zoneaction.ReleaseSession
	releaseReservation zoneaction.ReleaseReservation
	use                game.CampaignScriptUse
	useReservation     *game.SecuritySwitchUse
	sessionKey         string
	generation         uint64
	transport          uint64
	startedAt          time.Time
	sourceTime         uint64
	releasePacket      []byte
	isStarted          bool
	isStopped          bool
}

// beginSecuritySwitchLocked owns the registry lock acquired by handleScriptUse.
func (e campaignInteractionRuntime) beginSecuritySwitchLocked(packet raknet.Packet, command raknet.ActionCommandData,
	sessionKey string, member gameplayPeerSession, use game.CampaignScriptUse,
) ([][]byte, error) {
	defer e.registry.mutex.Unlock()
	at := e.now()
	if member.isZoneTerminal() || member.isEnemyStunActive(at) || member.isEnemySleepActive(at) || member.isEnemyFearActive(at) ||
		member.campaignScheduleSession().Has(zoneaction.ScheduleInteractable, use.Invocation.TargetObjectID) {
		packets, err := e.rejectScriptUse(command, "security switch unavailable")
		if err != nil {
			return nil, fmt.Errorf("switchReject: %w", err)
		}
		return packets, nil
	}
	ack, err := actionraknet.Accept(command, game.SecuritySwitchAbility, packet.SourceTime, securitySwitchHitDelay, securitySwitchReleaseDelay)
	if err != nil {
		return nil, fmt.Errorf("switchAccept: %w", err)
	}
	releasePacket, err := abilityraknet.ReleaseResponse(command.Common.Unknown[0], util.HashID(game.SecuritySwitchAbility), 0,
		packet.SourceTime, securitySwitchHitDelay, securitySwitchReleaseDelay)
	if err != nil {
		return nil, fmt.Errorf("switchRelease: %w", err)
	}
	animation, err := abilityraknet.Animation(use.Invocation.SourceObjectID, "pickup", packet.SourceTime)
	if err != nil {
		return nil, fmt.Errorf("switchAnimation: %w", err)
	}
	stopped, err := marshalZonePlayerStop(use.Invocation.SourceObjectID, member.playerPosition)
	if err != nil {
		return nil, fmt.Errorf("switchStopMarshal: %w", err)
	}
	release := member.abilityReleaseSession()
	releaseReservation, isReserved := release.Reserve(at, securitySwitchReleaseDelay)
	if !isReserved {
		packets, err := e.rejectScriptUse(command, "security switch release unavailable")
		if err != nil {
			return nil, fmt.Errorf("switchReleaseReject: %w", err)
		}
		return packets, nil
	}
	useReservation, err := member.zone.Script().ReserveSecuritySwitch(use)
	if err != nil {
		release.Rollback(releaseReservation)
		packets, rejectErr := e.rejectScriptUse(command, "security switch already reserved")
		if rejectErr != nil {
			return nil, fmt.Errorf("switchUseReject: %w", errors.Join(err, rejectErr))
		}
		return packets, nil
	}
	run := &campaignSecuritySwitchRun{runtime: e, world: member.zone, release: release,
		releaseReservation: releaseReservation, use: use, useReservation: useReservation,
		sessionKey: sessionKey, generation: member.generation, transport: member.transportGeneration,
		startedAt: at, sourceTime: packet.SourceTime, releasePacket: releasePacket}
	err = member.stopPlayerMovement(at)
	if err != nil {
		run.Stop()
		return nil, fmt.Errorf("switchStop: %w", err)
	}
	producers := []raknet.ScheduledPacketProducer{
		{Delay: securitySwitchHitDelay, Produce: run.hit},
		{Delay: securitySwitchReleaseDelay, Produce: run.finish},
	}
	var cancel raknet.CancelSchedule
	switch {
	case packet.ScheduleGroupResult != nil:
		cancel, err = packet.ScheduleGroupResult(producers, run.fail)
	case packet.ScheduleGroup != nil:
		cancel, err = packet.ScheduleGroup(producers)
	default:
		err = errors.New("switch scheduler unavailable")
	}
	if err != nil || cancel == nil {
		if cancel != nil {
			cancel()
		}
		run.Stop()
		if err == nil {
			err = errors.New("switch cancellation unavailable")
		}
		return nil, fmt.Errorf("switchSchedule: %w", err)
	}
	err = member.campaignScheduleSession().Add(zoneaction.ScheduleInteractable, use.Invocation.TargetObjectID, run, cancel, nil)
	if err != nil {
		cancel()
		run.Stop()
		return nil, fmt.Errorf("switchTrack: %w", err)
	}
	err = packet.AfterResponseCommit(run.start)
	if err != nil {
		member.campaignScheduleSession().Remove(zoneaction.ScheduleInteractable, use.Invocation.TargetObjectID, run)
		cancel()
		run.Stop()
		return nil, fmt.Errorf("switchStartCommit: %w", err)
	}
	e.registry.sessions[sessionKey] = member
	return append(append([][]byte{ack}, stopped...), animation), nil
}

func (e *campaignSecuritySwitchRun) start() {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isStarted || e.isStopped || !e.release.IsCurrent(e.releaseReservation) {
		return
	}
	e.isStarted = true
	e.world.DispatchPlacedDoorEvent(e.use.Invocation.InteractableEvents.StartHash, e.sourceTime)
}

func (e *campaignSecuritySwitchRun) Stop() {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	e.stopLocked(e.runtime.now())
}

func (e *campaignSecuritySwitchRun) stopLocked(at time.Time) {
	if e.isStopped {
		return
	}
	e.isStopped = true
	e.world.Script().ReleaseSecuritySwitch(e.useReservation)
	if e.isStarted {
		e.world.DispatchPlacedDoorEvent(e.use.Invocation.InteractableEvents.EndHash,
			advanceHeroArrivalTimestamp(e.sourceTime, e.startedAt, at))
		e.release.Complete(e.releaseReservation, at)
		return
	}
	e.release.Rollback(e.releaseReservation)
}

func (e *campaignSecuritySwitchRun) current(member gameplayPeerSession, isFound bool) bool {
	return isFound && member.zone == e.world && member.generation == e.generation &&
		member.transportGeneration == e.transport && member.deployedObjectID == e.use.Invocation.SourceObjectID &&
		member.deployedHitPoint() > 0 && !member.isZoneTerminal() && e.release.IsCurrent(e.releaseReservation)
}

func (e *campaignSecuritySwitchRun) hit() ([][]byte, error) {
	registry := e.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	e.mutex.Lock()
	defer e.mutex.Unlock()
	if e.isStopped {
		return nil, nil
	}
	at := e.runtime.now()
	member, isFound := registry.sessions[e.sessionKey]
	if !e.isStarted || !e.current(member, isFound) ||
		member.isEnemyStunActive(at) || member.isEnemySleepActive(at) || member.isEnemyFearActive(at) {
		e.stopLocked(at)
		return nil, nil
	}
	isClear := e.isSecurityZoneClear()
	use := e.use
	if isClear {
		use.UseCount = game.SecuritySwitchClearUseCount
	}
	timestamp := e.sourceTime + uint64(securitySwitchHitDelay/time.Millisecond)
	packets, err := objectraknet.SecuritySwitchUse(use, timestamp)
	if err != nil {
		return nil, fmt.Errorf("switchHitPackets: %w", err)
	}
	_, err = e.world.Script().CommitSecuritySwitchHit(e.useReservation, isClear)
	if err != nil {
		return nil, fmt.Errorf("switchHitCommit: %w", err)
	}
	registry.queueChannelPresentationLocked(e.world, packets)
	if isClear {
		e.world.DispatchPlacedDoorEvent(e.use.Invocation.InteractableEvents.OptionalHash, timestamp)
	}
	return nil, nil
}

func (e *campaignSecuritySwitchRun) isSecurityZoneClear() bool {
	npc := e.world.NPCs()
	if npc == nil {
		return true
	}
	for _, enemy := range npc.LiveSnapshots() {
		if enemy.Faction == zonenpc.FactionNonPlayerAligned && !enemy.Plan.IsFixture && enemy.HitPoint > 0 &&
			enemy.Plan.Position.Sub(e.use.Invocation.Position).Length() <= 20 &&
			len(npc.Threats(enemy.Plan.ObjectID)) > 0 {
			return false
		}
	}
	return true
}

func (e *campaignSecuritySwitchRun) finish() ([][]byte, error) {
	registry := e.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	member, isFound := registry.sessions[e.sessionKey]
	isCurrent := e.current(member, isFound)
	e.Stop()
	if isFound && member.generation == e.generation && member.campaignSchedule != nil {
		member.campaignSchedule.Remove(zoneaction.ScheduleInteractable, e.use.Invocation.TargetObjectID, e)
	}
	if !isCurrent {
		return nil, nil
	}
	return [][]byte{e.releasePacket}, nil
}

func (e *campaignSecuritySwitchRun) fail(cause error) {
	packets, err := e.finish()
	if (err != nil || cause != nil) && e.runtime.logger != nil {
		e.runtime.logger.Printf("Security switch schedule ended target=%d: %v", e.use.Invocation.TargetObjectID, errors.Join(cause, err))
	}
	if len(packets) == 0 {
		return
	}
	registry := e.runtime.registry
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	member, isFound := registry.sessions[e.sessionKey]
	if isFound && member.generation == e.generation && member.transportGeneration == e.transport {
		member.queuePackets(packets)
		registry.sessions[e.sessionKey] = member
	}
}
