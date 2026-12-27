package gameplay

import (
	"errors"
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/zone"
	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	actionraknet "github.com/darkspinnet/darkspin/server/zone/action/raknet103"
	zonedifficulty "github.com/darkspinnet/darkspin/server/zone/difficulty"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

const (
	campaignNashiraFirstSplitHealthFraction  = float32(0.66)
	campaignNashiraSecondSplitHealthFraction = float32(0.33)
)

type campaignNashiraSplitPlan struct {
	world          *zone.Zone
	objectID       uint32
	targetID       uint32
	isThreatTarget bool
	clone          zonenpc.SpawnPlan
	cloneCount     int
}

type campaignNashiraSplitRun struct {
	runtime   campaignNPCActionRuntime
	plan      campaignNashiraSplitPlan
	timestamp uint64
	releaseAt time.Time
	slides    []campaignNashiraSlide
}

type campaignNashiraSlide struct {
	objectID    uint32
	source      game.Vec3
	destination game.Vec3
	startsAt    time.Time
	endsAt      time.Time
	isStarted   bool
	isFinished  bool
}

func (e campaignNPCActionRuntime) startNashiraSplit(plan campaignNashiraSplitPlan, timestamp uint64) ([][]byte, error) {
	npcSession := plan.world.NPCs()
	boss, isFound := npcSession.LiveNPC(plan.objectID)
	if !isFound {
		npcSession.FinishNashiraSplitActor(plan.objectID, plan.clone.ObjectID)
		return nil, nil
	}
	packets, err := npcraknet.StopAtPose(plan.objectID, boss.Plan.Position, boss.Facing)
	if err != nil {
		npcSession.FinishNashiraSplitActor(plan.objectID, plan.clone.ObjectID)
		return nil, fmt.Errorf("splitWindupStop: %w", err)
	}
	animation, err := npcraknet.AnimationState(plan.objectID, zonenpc.NashiraSplitWindupAnimation, timestamp)
	if err != nil {
		npcSession.FinishNashiraSplitActor(plan.objectID, plan.clone.ObjectID)
		return nil, fmt.Errorf("splitWindupAnimation: %w", err)
	}
	run := &campaignNashiraSplitRun{
		runtime: e, plan: plan,
		timestamp: timestamp + uint64(zonenpc.NashiraSplitWindup/time.Millisecond),
	}
	err = run.schedule(zonenpc.NashiraSplitWindup, run.begin)
	if err != nil {
		npcSession.FinishNashiraSplitActor(plan.objectID, plan.clone.ObjectID)
		return nil, fmt.Errorf("splitWindupSchedule: %w", err)
	}
	return append(packets, animation), nil
}

func (s *gameplayPeerSession) recordCampaignNashiraSplitReadiness(result zonenpc.DamageResult) {
	if s == nil || s.zone == nil || s.zone.NPCs() == nil ||
		result.ObjectID == 0 || result.Damage <= 0 || result.IsDefeated || result.IsDamageImmune {
		return
	}
	npcSession := s.zone.NPCs()
	nashira, isFound := npcSession.LiveNPC(result.ObjectID)
	now := time.Now()
	if !isFound || nashira.Plan.OwnerObjectID != 0 || !zonenpc.IsNashiraNoun(nashira.Plan.NounName) || nashira.IsNashiraSplitActive(now) {
		return
	}
	cloneCount := len(npcSession.NashiraDuplicateObjectIDs(result.ObjectID))
	if cloneCount >= 2 {
		return
	}
	threshold := campaignNashiraFirstSplitHealthFraction
	if cloneCount == 1 {
		threshold = campaignNashiraSecondSplitHealthFraction
	}
	maximumHitPoint := nashira.Plan.NPCProfile.HitPoint
	if maximumHitPoint > 0 && result.HitPoint <= maximumHitPoint*threshold {
		npcSession.MarkNashiraSplitReady(result.ObjectID)
	}
}

func (e campaignNPCActionRuntime) produceNashiraSplit(sessionKey string, generation uint64, source zonenpc.Snapshot, timestamp uint64) ([][]byte, bool, error) {
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || !member.isCampaignNPCSourceGenerationActive(generation, source.Plan.ObjectID, source.ActionGeneration) {
		e.registry.mutex.Unlock()
		return nil, false, nil
	}
	plan, err := member.planCampaignNashiraSplit(source.Plan.ObjectID, source.ActionGeneration, e.now())
	e.registry.mutex.Unlock()
	if err != nil {
		return nil, true, fmt.Errorf("nashiraSplitPlan: %w", err)
	}
	if plan == nil {
		return nil, false, nil
	}
	packets, err := e.startNashiraSplit(*plan, timestamp)
	if err != nil {
		return packets, true, fmt.Errorf("nashiraSplitStart: %w", err)
	}
	return packets, true, nil
}

func (s *gameplayPeerSession) planCampaignNashiraSplit(sourceID uint32, actionGeneration uint64, now time.Time) (*campaignNashiraSplitPlan, error) {
	npcSession := s.zone.NPCs()
	nashira, isFound := npcSession.LiveNPC(sourceID)
	if !isFound || !nashira.IsNashiraSplitReady() || nashira.IsNashiraSplitActive(now) {
		return nil, nil
	}
	cloneCount := len(npcSession.NashiraDuplicateObjectIDs(sourceID))
	if cloneCount >= 2 {
		return nil, nil
	}
	objectID, err := s.reserveCampaignObjectID()
	if err != nil {
		return nil, fmt.Errorf("cloneReserve: %w", err)
	}
	clone := campaignNashiraClonePlan(nashira, objectID)
	profile, err := zonedifficulty.ProjectOwnedSummon(s.zone.DirectorDefinition(), clone.NounName)
	if err != nil {
		return nil, fmt.Errorf("cloneProfile: %w", err)
	}
	clone.NPCProfile = profile
	if !npcSession.BeginNashiraSplit(sourceID, objectID, actionGeneration, now) {
		return nil, nil
	}
	// The installed split captures GetBestTarget before the windup.
	targetID, isThreatTarget := campaignNPCSplitTarget(s.zone, nashira)
	return &campaignNashiraSplitPlan{
		world: s.zone, objectID: sourceID, targetID: targetID, isThreatTarget: isThreatTarget,
		clone: clone, cloneCount: cloneCount,
	}, nil
}

func campaignNashiraClonePlan(nashira zonenpc.Snapshot, objectID uint32) zonenpc.SpawnPlan {
	plan := nashira.FacingSpawnPlan()
	plan.NPCPassiveRank = 0
	plan.InvincitronRage = zonenpc.InvincitronRage{}
	plan.ObjectID = objectID
	plan.OwnerObjectID = nashira.Plan.ObjectID
	plan.LocusID = 0
	plan.MarkerSetName = ""
	plan.Experience = 0
	plan.Kind = 0
	plan.IsCaptain = false
	plan.IsElite = false
	plan.IsBoss = false
	plan.IsLootSuppressed = true
	plan.IsExperienceSuppressed = true
	plan.IsEncounterAuxiliary = true
	plan.BossIdentity = zonenpc.BossIdentity{}
	plan.InitialHitPoint = nashira.HitPoint
	profile, isProfileFound := zonenpc.ActionProfileForPlan(nashira.Plan)
	plan.ActionProfile = zonenpc.NashiraCloneProfile(profile)
	plan.IsActionKnown = isProfileFound
	return plan
}

func (e *campaignNashiraSplitRun) schedule(delay time.Duration, execute func()) error {
	if e.runtime.timer == nil || e.plan.world.Timeline() == nil {
		return errors.New("Nashira split timeline unavailable")
	}
	key := fmt.Sprintf("nashira-split:%d:%d", e.plan.objectID, e.plan.clone.ObjectID)
	err := e.plan.world.Timeline().Schedule(key, delay, execute, e.runtime.timer.Schedule)
	if err != nil {
		return fmt.Errorf("nashiraSplitSchedule: %w", err)
	}
	return nil
}

func (e *campaignNashiraSplitRun) begin() {
	err := e.publishSplit()
	if err != nil {
		e.abort(err)
	}
}

func (e *campaignNashiraSplitRun) publishSplit() error {
	world := e.plan.world
	r := e.runtime.registry
	r.mutex.Lock()
	defer r.mutex.Unlock()
	npcSession := world.NPCs()
	boss, isFound := npcSession.LiveNPC(e.plan.objectID)
	if !isFound || !world.IsActive() {
		npcSession.FinishNashiraSplitActor(e.plan.objectID, e.plan.clone.ObjectID)
		return nil
	}
	if len(npcSession.NashiraDuplicateObjectIDs(e.plan.objectID)) != e.plan.cloneCount {
		npcSession.FinishNashiraSplitActor(e.plan.objectID, e.plan.clone.ObjectID)
		return nil
	}
	plans := []zonenpc.SpawnPlan{e.plan.clone}
	if e.plan.cloneCount > 0 || boss.HitPoint <= boss.Plan.NPCProfile.HitPoint*campaignNashiraSecondSplitHealthFraction {
		objectID, err := world.ReserveObjectIDs(1)
		if err != nil {
			return fmt.Errorf("splitSecondClone: %w", err)
		}
		clone := e.plan.clone.Clone()
		clone.ObjectID = objectID
		plans = append(plans, clone)
	}
	now := e.runtime.now()
	target, isTargetFound := world.NPCTargetForNPC(boss.Plan.ObjectID, e.plan.targetID)
	targetID := uint32(0)
	direction := boss.Facing
	if isTargetFound && target.HitPoint > 0 {
		target, sampleErr := r.sampleNPCTargetLocked(world, target, now)
		if sampleErr != nil {
			return fmt.Errorf("splitTarget: %w", sampleErr)
		}
		targetID = target.ObjectID
		direction = target.Position.Sub(boss.Plan.Position)
	}
	plans, isAdmitted, err := npcSession.AdmitNashiraSplit(e.plan.objectID, e.plan.clone.ObjectID, plans, targetID, now)
	if err != nil {
		return fmt.Errorf("splitAdmit: %w", err)
	}
	if !isAdmitted {
		return nil
	}
	e.releaseAt = now.Add(zonenpc.NashiraSplitRelease)
	e.slides = append(e.slides, campaignNashiraSlide{objectID: e.plan.objectID, source: boss.Plan.Position})
	for _, plan := range plans {
		e.slides = append(e.slides, campaignNashiraSlide{objectID: plan.ObjectID, source: plan.Position})
	}
	if targetID != 0 && e.plan.isThreatTarget {
		for _, plan := range plans {
			// AlertObject owns the native aggro-mode gate and the first-alert
			// flag. Clone admission already suppressed the first aggro action.
			_, _, alertErr := npcSession.AlertObject(plan.ObjectID, targetID)
			if alertErr != nil {
				rollbackErr := npcSession.RollbackAdd(plans)
				return fmt.Errorf("splitCloneAlert[%d]: %w", plan.ObjectID, errors.Join(alertErr, rollbackErr))
			}
		}
	}
	err = world.PublishNPCSpawn(zoneprojection.NPCSpawn{Plans: plans, TargetObjectID: targetID, IsDormant: targetID == 0}, 0, 0)
	if err != nil {
		rollbackErr := npcSession.RollbackAdd(plans)
		return fmt.Errorf("splitPublish: %w", errors.Join(err, rollbackErr))
	}
	slots := []int{0, 1, 2}[:len(e.slides)]
	random := world.NPCRandom()
	if random == nil {
		return errors.New("Nashira split random source unavailable")
	}
	for index := len(slots) - 1; index > 0; index-- {
		other := int(random.Float64() * float64(index+1))
		slots[index], slots[other] = slots[other], slots[index]
	}
	burst, err := npcraknet.NashiraSplitBurst(boss.Plan.ObjectID)
	if err != nil {
		return fmt.Errorf("splitBurst: %w", err)
	}
	packets := [][]byte{burst}
	for index := range e.slides {
		slide := &e.slides[index]
		slide.startsAt = now
		if index == 0 {
			// The original yields once before resuming avoidance and sliding.
			slide.startsAt = now.Add(campaignPursuitFallbackTick)
		}
		slide.destination = slide.source
		if slot := slots[index]; slot < 2 {
			distance := 6 + 2*float32(random.Float64())
			desired := nashiraSplitDestination(boss.Plan.Position, direction, slot, distance)
			projected, isProjected, projectionErr := zoneaction.NPCProjectPosition(world.Navigation(), desired, boss.NavigationRadius(), boss.Navigation)
			if projectionErr != nil {
				return fmt.Errorf("splitDestination: %w", projectionErr)
			}
			if isProjected {
				slide.destination = projected
			}
		}
		distance := slide.destination.Sub(slide.source).Length()
		slide.endsAt = slide.startsAt.Add(time.Duration(float64(distance/zonenpc.NashiraSplitSpeed) * float64(time.Second)))
		animation, animationErr := npcraknet.AnimationState(slide.objectID, zonenpc.NashiraSplitSlideAnimation, e.timestamp)
		if animationErr != nil {
			return fmt.Errorf("splitAnimation: %w", animationErr)
		}
		packets = append(packets, animation)
	}
	// Transfer clone births and split animations into the recipient FIFO
	// before any slide can queue its attached shader.
	r.queueChannelPresentationLocked(world, packets)
	err = e.updateSlidesLocked(now)
	if err != nil {
		return fmt.Errorf("splitStartSlides: %w", err)
	}
	return nil
}

func nashiraSplitDestination(source game.Vec3, direction game.Vec3, slot int, distance float32) game.Vec3 {
	length := direction.Length()
	if length == 0 {
		return source
	}
	perpendicular := game.Vec3{X: -direction.Y, Y: direction.X, Z: direction.Z}
	if slot == 1 {
		perpendicular.X = -perpendicular.X
		perpendicular.Y = -perpendicular.Y
	}
	return source.Add(perpendicular.Scale(distance / length))
}

func (e *campaignNashiraSplitRun) advance() {
	r := e.runtime.registry
	r.mutex.Lock()
	err := e.updateSlidesLocked(e.runtime.now())
	r.mutex.Unlock()
	if err != nil {
		e.abort(err)
	}
}

func (e *campaignNashiraSplitRun) updateSlidesLocked(now time.Time) error {
	if !e.plan.world.IsActive() {
		return e.finishLocked()
	}
	npcSession := e.plan.world.NPCs()
	_, isBossAlive := npcSession.LiveNPC(e.plan.objectID)
	if !isBossAlive {
		return e.finishLocked()
	}
	packets := make([][]byte, 0, len(e.slides)*2)
	isMoving := false
	for index := range e.slides {
		slide := &e.slides[index]
		if slide.isFinished {
			continue
		}
		if now.Before(slide.startsAt) {
			isMoving = true
			continue
		}
		if !slide.isStarted {
			actor, isStarted := npcSession.StartNashiraSplitSlide(slide.objectID, e.plan.clone.ObjectID, slide.destination, slide.endsAt)
			if !isStarted {
				slide.isFinished = true
				continue
			}
			slide.isStarted = true
			shaderErr := e.publishShaderLocked(slide.objectID)
			if shaderErr != nil && e.runtime.logger != nil {
				e.runtime.logger.Printf("Nashira split shader failed object=%d: %v", slide.objectID, shaderErr)
			}
			if actor.Plan.Position != slide.destination {
				jump, jumpErr := actionraknet.ChargeSlide(slide.objectID, actor.Plan.Position, slide.destination, zonenpc.NashiraSplitSpeed)
				if jumpErr != nil {
					return fmt.Errorf("splitSlide: %w", jumpErr)
				}
				packets = append(packets, jump)
			}
		}
		slide.isFinished = !now.Before(slide.endsAt)
		position := slide.destination
		if !slide.isFinished {
			fraction := float32(float64(now.Sub(slide.startsAt)) / float64(slide.endsAt.Sub(slide.startsAt)))
			position = slide.source.Add(slide.destination.Sub(slide.source).Scale(fraction))
			isMoving = true
		}
		actor, isMoved := npcSession.MoveNashiraSplitActor(slide.objectID, e.plan.clone.ObjectID, position)
		if isMoved && slide.isFinished && slide.source != slide.destination {
			pose, err := npcraknet.RestorePose(slide.objectID, position, actor.Facing)
			if err != nil {
				return fmt.Errorf("splitArrival: %w", err)
			}
			packets = append(packets, pose)
		}
	}
	e.runtime.registry.queueChannelPresentationLocked(e.plan.world, packets)
	if !isMoving && !now.Before(e.releaseAt) {
		return e.finishLocked()
	}
	delay := e.releaseAt.Sub(now)
	if isMoving {
		delay = campaignPursuitFallbackTick
	}
	err := e.schedule(delay, e.advance)
	if err != nil {
		return fmt.Errorf("splitAdvanceSchedule: %w", err)
	}
	return nil
}

func (e *campaignNashiraSplitRun) finishLocked() error {
	npcSession := e.plan.world.NPCs()
	defer e.runtime.registry.commitChannelRemovalsLocked()
	if len(e.slides) == 0 {
		npcSession.FinishNashiraSplitActor(e.plan.objectID, e.plan.clone.ObjectID)
		return nil
	}
	var packets [][]byte
	var retireErr error
	elapsed := max(time.Duration(0), min(zonenpc.NashiraSplitRelease, e.runtime.now().Sub(e.releaseAt.Add(-zonenpc.NashiraSplitRelease))))
	timestamp := e.timestamp + uint64(elapsed/time.Millisecond)
	for _, slide := range e.slides {
		actor, isFinished := npcSession.FinishNashiraSplitActor(slide.objectID, e.plan.clone.ObjectID)
		if !isFinished {
			continue
		}
		if actor.IsDefeated || actor.IsActionStarted {
			continue
		}
		if slide.isStarted && !slide.isFinished {
			stops, err := npcraknet.StopAtPose(slide.objectID, actor.Plan.Position, actor.Facing)
			if err != nil {
				retireErr = errors.Join(retireErr, fmt.Errorf("splitCancelSlide: %w", err))
			} else {
				packets = append(packets, stops...)
			}
		}
		reset, err := npcraknet.ResetAnimation(slide.objectID, timestamp)
		if err != nil {
			retireErr = errors.Join(retireErr, fmt.Errorf("splitReset: %w", err))
		} else {
			packets = append(packets, reset)
		}
	}
	e.runtime.registry.queueChannelPresentationLocked(e.plan.world, packets)
	if retireErr != nil {
		return fmt.Errorf("splitRetire: %w", retireErr)
	}
	return nil
}

func (e *campaignNashiraSplitRun) publishShaderLocked(objectID uint32) error {
	registry := e.runtime.registry
	effects, err := registry.allocateNPCPresentationLocked(e.plan.world, e.runtime.effectPool, objectID)
	if err != nil {
		return fmt.Errorf("splitShaderSlot: %w", err)
	}
	effects.nashiraSplitToken = e.plan.clone.ObjectID
	packet, err := npcraknet.NashiraSplitShader(objectID, effects.slots[0].slot+1)
	if err == nil {
		err = registry.publishChannelEffectsLocked(effects, [][]byte{packet})
	}
	if err != nil {
		effects.Retire()
		return fmt.Errorf("splitShaderPublish: %w", err)
	}
	return nil
}

func (e *channelEffects) isNashiraSplitShaderObsolete() bool {
	if e.nashiraSplitToken == 0 {
		return false
	}
	if !e.world.IsActive() {
		return true
	}
	actor, isFound := e.world.NPCs().LiveNPC(e.slots[0].objectID)
	return !isFound || !actor.IsNashiraSplitShaderOwned(e.nashiraSplitToken, time.Now())
}

func (e *campaignNashiraSplitRun) abort(cause error) {
	r := e.runtime.registry
	r.mutex.Lock()
	err := e.finishLocked()
	r.mutex.Unlock()
	if e.runtime.logger != nil {
		e.runtime.logger.Printf("RakNet Nashira split interrupted object=%d: %v", e.plan.objectID, errors.Join(cause, err))
	}
}
