package npc

import (
	"errors"
	"fmt"
	"math"
	"slices"

	zoneaction "github.com/darkspinnet/darkspin/server/zone/action"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

// Threat is one explicit target entry. Numeric AggroType modes deliberately
// carry no behavioral names: these gates do not establish proximity policy.
type Threat struct {
	ObjectID uint32
	Amount   float32
}

type AddThreatRequest struct {
	ObjectID             uint32
	TargetObjectID       uint32
	Amount               float32
	TargetThreatIncrease float32
	TargetThreatDecrease float32
	ReasonFlags          uint32
}

// AlertObject ports build-103 sub_9E4870. Duplicates never modify threat or first-alert
// state, even when the current combat target has subsequently been cleared.
func (e *Session) AlertObject(objectID, targetObjectID uint32) (Snapshot, bool, error) {
	if e == nil || objectID == 0 || targetObjectID == 0 {
		return Snapshot{}, false, errors.New("npc alert invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	npc, isAdded, err := e.alertObjectLocked(objectID, targetObjectID)
	if err != nil {
		return Snapshot{}, false, fmt.Errorf("alertObject: %w", err)
	}
	return npc, isAdded, nil
}

// alertObjectLocked shares the recovered primitive with server propagation.
// The caller holds e.mu. Assigning a combat target is a server bridge; the
// native primitive itself only updates threat and first-alert state.
func (e *Session) alertObjectLocked(objectID, targetObjectID uint32) (Snapshot, bool, error) {
	npc, isFound := e.npcs[objectID]
	if !isFound || npc.IsDefeated || !npc.IsPublished || npc.HitPoint <= 0 {
		return Snapshot{}, false, fmt.Errorf("npcAlertUnavailable: %d", objectID)
	}
	if !npc.IsScenarioAIEnabled() || npc.Plan.IsFixture || npc.Plan.NPCProfile.AggroType != 0 {
		return npc, false, nil
	}
	for _, threat := range npc.threats {
		if threat.ObjectID == targetObjectID {
			return npc, false, nil
		}
	}
	if len(npc.threats) == 0 && !npc.IsInitialAggroSet {
		npc.IsInitialAggroSet = true
		npc.InitialAggroAnimationFlag = npcFirstAlertFlag
	}
	npc.threats = append(slices.Clone(npc.threats), Threat{ObjectID: targetObjectID, Amount: 5})
	if npc.TargetObjectID == 0 {
		npc.TargetObjectID = targetObjectID
		npc.TargetFaction = FactionPlayerAligned
		target, isTargetFound := e.npcs[targetObjectID]
		if isTargetFound {
			npc.TargetFaction = target.Faction
		}
		npc.IsInvisibleToSecurityTeleporter = false
	}
	e.npcs[objectID] = npc
	e.trackAttacker(objectID, targetObjectID)
	return npc, true, nil
}

// AlertProjectileHits alerts the struck enemies and, for basic shots, nearby idle allies.
func (e *Session) AlertProjectileHits(sourceID uint32, hitIDs []uint32, areNeighborsIncluded bool) ([]Snapshot, error) {
	if sourceID == 0 || len(hitIDs) == 0 {
		return nil, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var alerts []Snapshot
	candidateIDs := hitIDs
	if areNeighborsIncluded {
		candidateIDs = e.objectIDs
	}
	for _, id := range candidateIDs {
		candidate, isFound := e.npcs[id]
		if !isFound || !candidate.IsPublished || candidate.IsDefeated || candidate.IsBirthPending ||
			candidate.HitPoint <= 0 || candidate.Plan.IsFixture || candidate.Faction != FactionNonPlayerAligned {
			continue
		}
		if areNeighborsIncluded && !slices.Contains(hitIDs, id) &&
			(candidate.TargetObjectID != 0 || !e.nearProjectileHit(candidate.Plan, hitIDs)) {
			continue
		}
		enemy, isAdded, err := e.alertObjectLocked(id, sourceID)
		if err != nil {
			return nil, fmt.Errorf("projectileAlert[%d]: %w", id, err)
		}
		if enemy.TargetObjectID == sourceID && (isAdded || !enemy.IsActionStarted) {
			alerts = append(alerts, enemy)
		}
	}
	return alerts, nil
}

func (e *Session) nearProjectileHit(candidate SpawnPlan, hitIDs []uint32) bool {
	const gap = float32(3)
	for _, id := range hitIDs {
		hit, isFound := e.npcs[id]
		if !isFound {
			continue
		}
		distance := gap + max(0, hit.Plan.NPCProfile.FootprintRadius) + max(0, candidate.NPCProfile.FootprintRadius)
		if zonegeometry.Distance(hit.Plan.Position, candidate.Position) <= distance {
			return true
		}
	}
	return false
}

// AddThreat ports build-103 sub_9E4640, including target attributes 86/87 and
// its positive minimum contribution. Combat still acquires eligible targets
// at the existing action boundaries.
func (e *Session) AddThreat(req AddThreatRequest) (Snapshot, bool, error) {
	if e == nil || req.ObjectID == 0 || req.TargetObjectID == 0 {
		return Snapshot{}, false, errors.New("npc threat invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	npc, isFound := e.npcs[req.ObjectID]
	if !isFound || npc.IsDefeated || !npc.IsPublished || npc.HitPoint <= 0 {
		return Snapshot{}, false, fmt.Errorf("npcThreatUnavailable: %d", req.ObjectID)
	}
	if npc.Plan.IsFixture || npc.Plan.NPCProfile.AggroType == 2 {
		return npc, false, nil
	}
	err := e.addThreatLocked(npc, req)
	if err != nil {
		return Snapshot{}, false, fmt.Errorf("addThreat: %w", err)
	}
	return e.npcs[req.ObjectID], true, nil
}

func (e *Session) addThreatLocked(npc Snapshot, req AddThreatRequest) error {
	adjusted := float32((1 + float64(req.TargetThreatIncrease)) * float64(req.Amount))
	amount := float32(float64(adjusted) - float64(req.TargetThreatDecrease)*float64(adjusted))
	if math.IsNaN(float64(amount)) || math.IsInf(float64(amount), 0) {
		return errors.New("npc threat amount invalid")
	}
	amount = max(float32(0.01), amount)
	npc.threats = slices.Clone(npc.threats)
	for index := range npc.threats {
		if npc.threats[index].ObjectID != req.TargetObjectID {
			continue
		}
		npc.threats[index].Amount += amount
		e.npcs[req.ObjectID] = npc
		return nil
	}
	e.appendThreatLocked(npc, req, amount)
	return nil
}

func (e *Session) appendThreatLocked(npc Snapshot, req AddThreatRequest, amount float32) {
	if len(npc.threats) == 0 && !npc.IsInitialAggroSet {
		if req.ReasonFlags&6 != 0 {
			npc.InitialAggroAnimationFlag = npcFirstAggroFlag
		} else if req.ReasonFlags&8 != 0 {
			npc.InitialAggroAnimationFlag = npcFirstAlertFlag
		}
	}
	npc.IsInitialAggroSet = true
	npc.threats = append(npc.threats, Threat{ObjectID: req.TargetObjectID, Amount: amount})
	e.npcs[req.ObjectID] = npc
	e.trackAttacker(req.ObjectID, req.TargetObjectID)
}

// At 0x9FED43, director minion activation adds 5 against each resolved
// player creature when the author enables its optional aggro flag.
func (e *Session) SeedDirectorSpawnThreat(objectID uint32, targets []AddThreatRequest) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	npc, isFound := e.npcs[objectID]
	if !isFound || npc.IsDefeated || !npc.IsPublished || npc.HitPoint <= 0 ||
		npc.Plan.IsFixture || npc.Plan.NPCProfile.AggroType == 2 {
		return nil
	}
	var threatErr error
	for _, req := range targets {
		if req.TargetObjectID == 0 {
			continue
		}
		req.ObjectID = objectID
		req.Amount = 5
		req.ReasonFlags = 2
		err := e.addThreatLocked(npc, req)
		if err != nil {
			threatErr = errors.Join(threatErr, fmt.Errorf("directorThreat[%d]: %w", req.TargetObjectID, err))
			continue
		}
		npc = e.npcs[objectID]
	}
	if threatErr != nil {
		return fmt.Errorf("directorThreat: %w", threatErr)
	}
	return nil
}

// CallForEntangleHelp is chunk 497's damage callback. It records the alert
// on each nearby ally while leaving action admission to the normal AI path.
func (e *Session) CallForEntangleHelp(sourceObjectID uint32, req AddThreatRequest) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	source, isFound := e.npcs[sourceObjectID]
	if !isFound || req.TargetObjectID == 0 {
		return nil
	}
	// Build 103's GetAggroForObject at A02C20 ignores the second Lua
	// argument and looks up the queried creature's own ID in its ledger.
	var targetSelfThreat float32
	if target, isTargetFound := e.npcs[req.TargetObjectID]; isTargetFound {
		targetSelfThreat = target.selfThreat()
	}
	for _, objectID := range e.objectIDs {
		ally := e.npcs[objectID]
		if objectID == sourceObjectID || !ally.IsPublished || ally.IsDefeated ||
			ally.HitPoint <= 0 || ally.Faction != source.Faction || ally.Plan.IsFixture ||
			ally.Plan.NPCProfile.AggroType == 2 || ally.TargetObjectID == req.TargetObjectID ||
			zonegeometry.DistanceSquared(ally.Plan.Position, source.Plan.Position) > 20*20 {
			continue
		}
		req.ObjectID = objectID
		req.Amount = float32(float64(ally.selfThreat()) - float64(targetSelfThreat) + 5)
		req.ReasonFlags = 1
		err := e.addThreatLocked(ally, req)
		if err != nil {
			return fmt.Errorf("entangleHelp[%d]: %w", objectID, err)
		}
	}
	return nil
}

func (e Snapshot) selfThreat() float32 {
	for _, threat := range e.threats {
		if threat.ObjectID == e.Plan.ObjectID {
			return threat.Amount
		}
	}
	return 0
}

// PetTargets restricts build 103 PetTargeting to engaged enemies. Direct
// acquisition can set the combat target before the first threat is recorded.
func (e *Session) PetTargets() []Snapshot {
	return slices.DeleteFunc(e.LiveSnapshots(), func(enemy Snapshot) bool {
		return enemy.Plan.NPCProfile.IsNonCombatant || enemy.TargetObjectID == 0 && len(enemy.threats) == 0
	})
}

func (e *Session) Threats(objectID uint32) []Threat {
	if e == nil {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return slices.Clone(e.npcs[objectID].threats)
}

func isAcquisitionEligible(npc Snapshot, target Target, excludedObjectID uint32) bool {
	if !target.IsAlive || target.ObjectID == excludedObjectID || target.Faction == npc.Faction ||
		target.IsStealthed && !npc.CanDetectStealth() {
		return false
	}
	return !IsHerbipod(npc.Plan) || isHerbipodTargetReachable(npc, target)
}

func isHerbipodTargetReachable(npc Snapshot, target Target) bool {
	profile, isFound := ActionProfileForPlan(npc.Plan)
	if !isFound || profile.AbilityName != "HomingSwarm" || profile.MovementSpeed > 0 {
		return true
	}
	distance, err := zoneaction.NPCStopDistance(profile.Range, npc.Plan.ActorFootprintRadius(), target.FootprintRadius)
	if err != nil {
		return true
	}
	return zonegeometry.Distance(npc.Plan.Position, target.Position) < distance
}

// TargetEncounterHeroes selects each new arrival's opponent independently of
// which party member triggered the wave. Deferred leaders have no actor yet.
func (e *Session) TargetEncounterHeroes(plans []SpawnPlan, heroes []Target) []SpawnPlan {
	e.mu.Lock()
	defer e.mu.Unlock()
	arrivals := slices.Clone(plans)
	for index, plan := range arrivals {
		npc, isFound := e.npcs[plan.ObjectID]
		if !isFound || npc.IsDefeated || npc.IsActionStarted || npc.IsFirstActionStarted ||
			npc.Plan.IsFixture || npc.Plan.OwnerObjectID != 0 || !npc.IsScenarioAIEnabled() {
			continue
		}
		selected := e.selectAcquisitionTarget(npc, heroes, 0, true)
		if selected.ObjectID == 0 {
			continue
		}
		// Build 103 scans threats in insertion order. Register the closest
		// in-range hero before the first object-ID-ordered proximity poll.
		npc = e.recordAggroContactsLocked(npc, []Target{selected}, 0)
		npc.TargetObjectID = selected.ObjectID
		npc.TargetFaction = selected.Faction
		npc.TargetOwner = selected.Owner
		e.npcs[plan.ObjectID] = npc
		arrivals[index].InitialTargetObjectID = selected.ObjectID
	}
	return arrivals
}

// Build 103 0xa22677 records trigger entries even while another target owns aggro.
// Repeated proximity scans must not keep adding threat for the same contact.
func (e *Session) recordAggroContactsLocked(npc Snapshot, targets []Target, excludedObjectID uint32) Snapshot {
	if npc.Plan.NPCProfile.AggroType == 2 || npc.Plan.NPCProfile.IsNonCombatant {
		return npc
	}
	radius := AcquisitionRange(npc.Plan, e.aggroRadius) + max(float32(0), npc.Plan.NPCProfile.FootprintRadius)
	for _, target := range targets {
		if !isAcquisitionEligible(npc, target, excludedObjectID) {
			continue
		}
		delta := npc.Plan.Position.Sub(target.Position)
		limit := radius + target.FootprintRadius
		if delta.X*delta.X+delta.Y*delta.Y+delta.Z*delta.Z > limit*limit {
			continue
		}
		isRecorded := false
		for _, threat := range npc.threats {
			if threat.ObjectID == target.ObjectID {
				isRecorded = true
				break
			}
		}
		if isRecorded {
			continue
		}
		npc.threats = slices.Clone(npc.threats)
		req := AddThreatRequest{ObjectID: npc.Plan.ObjectID, TargetObjectID: target.ObjectID, Amount: 5, ReasonFlags: 2}
		e.appendThreatLocked(npc, req, req.Amount)
		npc = e.npcs[npc.Plan.ObjectID]
	}
	return npc
}

// Build 103 0x9e3e50 checks existing threats in list order without a second radius test.
func (e *Session) selectAcquisitionTarget(npc Snapshot, targets []Target, excludedObjectID uint32, isRangeIgnored bool) Target {
	if npc.Plan.NPCProfile.AggroType != 2 {
		for _, threat := range npc.threats {
			for _, target := range targets {
				if target.ObjectID == threat.ObjectID && isAcquisitionEligible(npc, target, excludedObjectID) {
					return target
				}
			}
		}
	}
	var nearest Target
	nearestDistanceSquared := float32(math.MaxFloat32)
	acquisitionRadius := AcquisitionRange(npc.Plan, e.aggroRadius)
	actorRadius := max(float32(0), npc.Plan.NPCProfile.FootprintRadius)
	for _, target := range targets {
		if !isAcquisitionEligible(npc, target, excludedObjectID) {
			continue
		}
		delta := npc.Plan.Position.Sub(target.Position)
		distanceSquared := delta.X*delta.X + delta.Y*delta.Y + delta.Z*delta.Z
		radius := acquisitionRadius + target.FootprintRadius + actorRadius
		if !isRangeIgnored && distanceSquared > radius*radius {
			continue
		}
		if distanceSquared < nearestDistanceSquared {
			nearest = target
			nearestDistanceSquared = distanceSquared
		}
	}
	return nearest
}

// trackAttacker requires the session lock. A new threat entry contributes
// exactly one reciprocal attacker, preserving registration order.
func (e *Session) trackAttacker(objectID, targetObjectID uint32) {
	if e.attackersByObject == nil {
		e.attackersByObject = make(map[uint32][]uint32)
	}
	attackers := e.attackersByObject[targetObjectID]
	if slices.Contains(attackers, objectID) {
		return
	}
	e.attackersByObject[targetObjectID] = append(attackers, objectID)
}

func (e *Session) untrackAttackers(npc Snapshot) {
	for _, threat := range npc.threats {
		attackers := e.attackersByObject[threat.ObjectID]
		index := slices.Index(attackers, npc.Plan.ObjectID)
		if index < 0 {
			continue
		}
		if len(attackers) == 1 {
			delete(e.attackersByObject, threat.ObjectID)
			continue
		}
		e.attackersByObject[threat.ObjectID] = slices.Delete(attackers, index, index+1)
	}
}

// Attackers is the reciprocal side of the explicit threat ledger, including
// deployed hero targets that have no NPC controller in this session.
func (e *Session) Attackers(targetObjectID uint32) []uint32 {
	if e == nil || targetObjectID == 0 {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return slices.Clone(e.attackersByObject[targetObjectID])
}
