package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	zoneability "github.com/darkspinnet/darkspin/server/zone/ability"
	abilityraknet "github.com/darkspinnet/darkspin/server/zone/ability/raknet103"
)

type campaignTossRun struct {
	lob           *graviticLob
	grenade       *grenadeBounce
	cancel        raknet.CancelSchedule
	landingCancel raknet.CancelSchedule
	isLaunched    bool
	isLanded      bool
	isReleased    bool
}

func (e *campaignTossRun) stop() {
	if e == nil {
		return
	}
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	if e.landingCancel != nil {
		e.landingCancel()
		e.landingCancel = nil
	}
}

func (e campaignTossSchedule) produceLaunch() ([][]byte, error) {
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	peerSession, isFound := e.runtime.registry.sessions[e.sessionKey]
	if !e.isCurrent(peerSession, isFound) || e.run.isLaunched {
		return nil, nil
	}
	destination := sim.Position(e.plan.TargetPosition)
	enemies := e.runtime.registry.abilityTargetsLocked(e.runtime, peerSession, e.plan.Definition, e.packet.SourceTime)
	target, isTargetFound := enemies.NPC(e.plan.TargetObjectID)
	if isTargetFound && !target.IsDefeated && target.HitPoint > 0 {
		destination = sim.Position(target.Plan.Position)
	}
	launchTime := max(e.plan.Definition.HitDelay, e.runtime.now().Sub(e.startTime))
	plan, err := zoneability.RefreshTossLaunch(e.plan, destination, launchTime)
	if err != nil {
		return nil, fmt.Errorf("tossRefresh: %w", err)
	}
	if mesh := e.runtime.registry.abilityNavigationLocked(peerSession); mesh != nil {
		if plan.Definition.Toss.Behavior == sim.TossAbilityBehaviorTrapper && plan.Lob.BounceCount > 0 {
			height, isAdjusted := grenadeContactHeight(mesh, plan.Destination, destination)
			if isAdjusted {
				destination.Z = height
				plan, err = zoneability.RefreshTossLaunch(e.plan, destination, launchTime)
				if err != nil {
					return nil, fmt.Errorf("grenadeFlight: %w", err)
				}
			}
		}
		volume := e.runtime.program.ProjectileDefinition(plan.Definition.Toss.ProjectileNoun, 0).OtherVolume
		plan, err = clipLobObstacles(mesh, plan, volume)
		if err != nil {
			return nil, fmt.Errorf("tossScenery: %w", err)
		}
	}
	e.plan = plan
	packets, err := abilityraknet.TossLaunch(e.plan, e.projectileObjectID, e.packet.SourceTime)
	if err != nil {
		return nil, fmt.Errorf("tossLaunch: %w", err)
	}
	err = e.scheduleLandingLocked(peerSession)
	if err != nil {
		return nil, fmt.Errorf("tossFlight: %w", err)
	}
	e.run.isLaunched = true
	e.run.lob = newGraviticLob(e.runtime.now(), e.plan.LaunchPosition, e.plan.Lob)
	e.runtime.logger.Printf(
		"RakNet projectile trajectory launched kind=hero-toss projectile=%d source=%d target=%d ability=%q launch=(%.3f,%.3f,%.3f) destination=(%.3f,%.3f,%.3f) flight_ms=%d release_ms=%d launch_ms=%d target_refreshed=%t",
		e.projectileObjectID, e.sourceObjectID, e.plan.TargetObjectID,
		e.plan.Definition.Name, e.plan.LaunchPosition.X, e.plan.LaunchPosition.Y,
		e.plan.LaunchPosition.Z, e.plan.Destination.X, e.plan.Destination.Y,
		e.plan.Destination.Z, e.plan.Lob.Duration.Milliseconds(),
		e.plan.Definition.ReleaseDelay.Milliseconds(), launchTime.Milliseconds(),
		isTargetFound && !target.IsDefeated && target.HitPoint > 0,
	)
	return packets, nil
}

func (e campaignTossSchedule) scheduleLandingLocked(member gameplayPeerSession) error {
	delay := e.plan.Lob.Duration
	deadline := e.plan.Lob.StartTime + delay
	isSettled := e.run.grenade != nil
	if isSettled {
		delay = 0
		deadline = e.runtime.now().Sub(e.startTime)
	}
	elapses := []time.Duration{0}
	// Build 103 template 630 starts ProjectileLanded only after the last bounce.
	if e.plan.Definition.Toss.Behavior == sim.TossAbilityBehaviorTrapper && isSettled {
		elapses = []time.Duration{0, 500 * time.Millisecond, time.Second, e.plan.Definition.Toss.GrenadeTimer}
	}
	producers := make([]raknet.ScheduledPacketProducer, 0, len(elapses))
	for _, elapsed := range elapses {
		step := campaignTossLandingStep{schedule: e, elapsed: elapsed, deadline: deadline + elapsed}
		producers = append(producers, raknet.ScheduledPacketProducer{Delay: delay + elapsed, Produce: step.produce})
	}
	identity := gameplayProducerIdentityFromSession(e.sessionKey, member, true)
	producers = e.runtime.registry.producerGuard.scheduledProducersForIdentity(identity, producers)
	var cancel raknet.CancelSchedule
	var err error
	if e.packet.ScheduleGroupResult != nil {
		cancel, err = e.packet.ScheduleGroupResult(producers, e.fail)
	} else {
		cancel, err = e.packet.ScheduleProducers(producers)
	}
	if err != nil {
		return fmt.Errorf("tossLandingSchedule: %w", err)
	}
	e.run.landingCancel = cancel
	return nil
}
