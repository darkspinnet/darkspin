package npc

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/navigation"
	"github.com/darkspinnet/darkspin/server/sim"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
)

type Session struct {
	navigationTeleports    []NavigationTeleport
	attributeMirrorChanges map[uint32]bool
	attributeMirrorIDs     []uint32
	merakGeysers           map[uint32]MerakGeyser
	merakControllers       map[uint32]bool
	scenarioFixtureLedger
	startupRandom           *sim.SimulatorRandom
	navigationMesh          *navigation.Mesh
	navigationFootprints    map[uint32]game.NavigationFootprint
	mu                      sync.RWMutex
	objectIDLimit           uint32
	aggroRadius             float32
	defenseConversion       float32
	criticalTuning          sim.CriticalTuning
	affixDifficulty         uint32
	affixPlayerCount        uint32
	passiveHealthMultiplier float32
	passiveParticipantCount uint16
	affixRefreshAt          time.Time
	objectIDs               []uint32
	npcs                    map[uint32]Snapshot
	gravityFields           map[uint32]GravityField
	attackersByObject       map[uint32][]uint32
	infectionImmunities     map[uint32]time.Time
	infectionInstances      map[uint32]map[uint32]bool
}

func NewSession(objectIDLimit uint32, aggroRadius float32) *Session {
	return &Session{
		objectIDLimit:     objectIDLimit,
		aggroRadius:       aggroRadius,
		defenseConversion: 10,
		npcs:              make(map[uint32]Snapshot),
		attackersByObject: make(map[uint32][]uint32),
	}
}

func (s *Session) AggroRadius() float32 {
	if s == nil {
		return 0
	}
	return s.aggroRadius
}

// EffectiveAggroRange is the server's current acquisition policy using the
// authored AggroRange, with a session fallback for incomplete class data.
// The recovered Lua perception query does not establish acquisition policy.
func EffectiveAggroRange(profile game.CampaignNPCProfile, fallback float32) float32 {
	radius := profile.AggroRange
	if radius <= 0 || math.IsNaN(float64(radius)) || math.IsInf(float64(radius), 0) {
		return fallback
	}
	return radius
}

// EffectivePerceptionRange follows sub_9E8FC0. A nil classProfile means no
// NonPlayerClass is attached; a present class retains its authored range,
// including zero. Profile.IsKnown alone does not establish class presence.
func EffectivePerceptionRange(classProfile *game.CampaignNPCProfile) float32 {
	if classProfile == nil {
		return 20
	}
	return max(classProfile.AggroRange, classProfile.AlertRange)
}

// IsInPerceptionCircle implements nAgent.InPerceptionCircle, registered by
// sub_A05A90 and evaluated by sub_A059A0. center is the resolved perception
// center; targetRadius is the supplied Lua radius (zero when omitted).
// This read-only predicate neither acquires a target nor propagates alerts.
func IsInPerceptionCircle(
	classProfile *game.CampaignNPCProfile, center, target game.Vec3,
	targetRadius float32,
) bool {
	if !zonegeometry.IsFinite(center) || !zonegeometry.IsFinite(target) ||
		!zonegeometry.IsFiniteScalar(targetRadius) {
		return false
	}
	perceptionRange := EffectivePerceptionRange(classProfile)
	if !zonegeometry.IsFiniteScalar(perceptionRange) {
		return false
	}
	return perceptionRange > zonegeometry.Distance(center, target)-targetRadius
}

func (s *Session) Add(plans []SpawnPlan, targetObjectID uint32) error {
	plans, err := s.Admit(plans, targetObjectID)
	if err != nil {
		return fmt.Errorf("addAdmit: %w", err)
	}
	return nil
}

// Admit returns the canonical birth plans used by both authoritative state
// and client publication. The supplied plans remain unchanged.
func (s *Session) Admit(plans []SpawnPlan, targetObjectID uint32) ([]SpawnPlan, error) {
	if s == nil || targetObjectID == 0 {
		return nil, errors.New("zero target object")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	plans, err := s.admit(plans, targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("addCreate: %w", err)
	}
	return plans, nil
}

func (s *Session) admit(plans []SpawnPlan, targetObjectID uint32) ([]SpawnPlan, error) {
	plans, actorNavigations, err := s.prepareBirthPlans(plans, false)
	if err != nil {
		return nil, fmt.Errorf("admitPrepare: %w", err)
	}
	for index, plan := range plans {
		s.indexAttributeMirrorLocked(plan)
		actorNavigation := actorNavigations[index]
		s.objectIDs = append(s.objectIDs, plan.ObjectID)
		npc := Snapshot{
			Mutation:               MutationState{Generation: 1},
			IsNashiraPassiveActive: hasNashiraPassive(plan),
			GraphState:             initialGraphState(plan.NPCProfile.AIGraph),
			Navigation:             actorNavigation,
			Plan:                   plan, Origin: plan.Position, Faction: FactionNonPlayerAligned,
			Facing:   plan.InitialFacing(),
			HitPoint: plan.SpawnHitPoint(), ManaPoint: plan.NPCProfile.PowerPoint,
			TargetObjectID:               targetObjectID,
			TargetFaction:                FactionPlayerAligned,
			IsPublished:                  true,
			IsSpawnStealthActive:         isSpawnStealthedPlan(plan),
			IsNavigationCollisionEnabled: true,
			status:                       s.initialStatus(plan),
		}
		npc.startBirthPassives(time.Now())
		s.npcs[plan.ObjectID] = npc
	}
	return plans, nil
}

func (s *Session) CanAdd(plans []SpawnPlan, targetObjectID uint32) error {
	if s == nil || targetObjectID == 0 {
		return errors.New("zero target object")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.canAdd(plans)
}

// OwnedActiveCount returns the living published actors created by one NPC.
// Static encounter adds deliberately have no owner and therefore never count
// against an ability-owned population cap.
func (s *Session) OwnedActiveCount(ownerObjectID uint32) int {
	if s == nil || ownerObjectID == 0 {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	count := 0
	for _, objectID := range s.objectIDs {
		npc := s.npcs[objectID]
		if npc.Plan.OwnerObjectID != ownerObjectID || npc.IsDefeated ||
			!npc.IsPublished || npc.HitPoint <= 0 {
			continue
		}
		count++
	}
	return count
}

func (s *Session) AddDormant(plans []SpawnPlan) error {
	plans, err := s.AdmitDormant(plans)
	if err != nil {
		return fmt.Errorf("dormantAdmit: %w", err)
	}
	return nil
}

// AdmitDormant returns canonical published births without acquiring a target.
func (s *Session) AdmitDormant(plans []SpawnPlan) ([]SpawnPlan, error) {
	if s == nil {
		return nil, errors.New("nil npc session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	plans, actorNavigations, err := s.prepareBirthPlans(plans, true)
	if err != nil {
		return nil, fmt.Errorf("dormantPrepare: %w", err)
	}
	for index, plan := range plans {
		s.objectIDs = append(s.objectIDs, plan.ObjectID)
		actorNavigation := actorNavigations[index]
		npc := Snapshot{
			Mutation:               MutationState{Generation: 1},
			IsNashiraPassiveActive: hasNashiraPassive(plan),
			GraphState:             initialGraphState(plan.NPCProfile.AIGraph),
			Navigation:             actorNavigation,
			Plan:                   plan, Origin: plan.Position, Faction: FactionNonPlayerAligned,
			Facing:                          plan.InitialFacing(),
			HitPoint:                        plan.SpawnHitPoint(),
			ManaPoint:                       plan.NPCProfile.PowerPoint,
			IsPublished:                     true,
			IsSpawnStealthActive:            isSpawnStealthedPlan(plan),
			IsNavigationCollisionEnabled:    true,
			IsInvisibleToSecurityTeleporter: plan.IsIntroductionHidden,
			status:                          s.initialStatus(plan),
		}
		npc.startBirthPassives(time.Now())
		s.npcs[plan.ObjectID] = npc
		s.recordScenarioFixtureAdmission(plan)
	}
	return plans, nil
}

// AddStaged records director-planned actors without exposing them to the
// retail client. They become published only when a live opposing target enters
// the ordinary aggro boundary, preventing client-owned idle movement from
// separating an actor's presentation from its authoritative position.
func (s *Session) AddStaged(plans []SpawnPlan) error {
	plans, err := s.AdmitStaged(plans)
	if err != nil {
		return fmt.Errorf("stagedAdmit: %w", err)
	}
	return nil
}

// AdmitStaged returns canonical births retained until ordinary acquisition.
func (s *Session) AdmitStaged(plans []SpawnPlan) ([]SpawnPlan, error) {
	if s == nil {
		return nil, errors.New("nil npc session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	plans, actorNavigations, err := s.prepareBirthPlans(plans, true)
	if err != nil {
		return nil, fmt.Errorf("stagedPrepare: %w", err)
	}
	for index, plan := range plans {
		s.objectIDs = append(s.objectIDs, plan.ObjectID)
		actorNavigation := actorNavigations[index]
		s.npcs[plan.ObjectID] = Snapshot{
			Mutation:               MutationState{Generation: 1},
			IsNashiraPassiveActive: hasNashiraPassive(plan),
			GraphState:             initialGraphState(plan.NPCProfile.AIGraph),
			Navigation:             actorNavigation,
			Plan:                   plan, Origin: plan.Position, Faction: FactionNonPlayerAligned,
			Facing:                          plan.InitialFacing(),
			HitPoint:                        plan.SpawnHitPoint(),
			ManaPoint:                       plan.NPCProfile.PowerPoint,
			IsSpawnStealthActive:            isSpawnStealthedPlan(plan),
			IsNavigationCollisionEnabled:    true,
			IsInvisibleToSecurityTeleporter: plan.IsIntroductionHidden,
			status:                          s.initialStatus(plan),
		}
	}
	return plans, nil
}

// Restore replaces the session with normalized checkpoint actors. In-flight
// targets, actions, modifiers, and movement are intentionally discarded; live
// NPCs resume idle at their saved position and defeated NPCs remain defeated.
func (s *Session) Restore(snapshots []Snapshot) error {
	if s == nil {
		return errors.New("nil npc session")
	}
	if len(snapshots) == 0 {
		return nil
	}
	fiendErr := ValidateNashiraFiends(snapshots)
	if fiendErr != nil {
		return fmt.Errorf("restoreFiends: %w", fiendErr)
	}
	plans := make([]SpawnPlan, 0, len(snapshots))
	for _, snapshot := range snapshots {
		err := snapshot.GraphState.Validate(snapshot.Plan.NPCProfile.AIGraph)
		if err != nil {
			return fmt.Errorf("restoreGraph[%d]: %w", snapshot.Plan.ObjectID, err)
		}
		plans = append(plans, snapshot.Plan)
	}
	mirrorErr := validateAttributeMirrorSnapshots(snapshots)
	if mirrorErr != nil {
		return fmt.Errorf("restoreMirror: %w", mirrorErr)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.objectIDs) != 0 || len(s.npcs) != 0 {
		return errors.New("npc restore requires empty session")
	}
	err := s.canAdd(plans)
	if err != nil {
		return fmt.Errorf("restoreValidate: %w", err)
	}
	for _, snapshot := range snapshots {
		plan := snapshot.Plan.Clone()
		plan.SupportIdleMovementBuff = 0
		if plan.ActionProfile.AbilityName == legacyNashiraFiendAbility {
			profile, isFiend := NashiraFiendProfile(plan.NounName)
			if isFiend {
				plan.ActionProfile = profile
			}
		}
		// Older saves can retain the removed extra defenses in an active profile.
		switch nounSpecies(plan.NounName) {
		case "citadelbasicgunner", "citadelspecialthree":
			plan.ActionProfile.PassiveEnergyDefense = 0
		}
		if plan.NPCPassiveRank == 0 {
			plan.NPCPassiveRank = EffectiveNPCRank(plan)
		}
		if !zonegeometry.IsFinite(snapshot.Origin) {
			return fmt.Errorf("restoreOrigin[%d]: invalid", plan.ObjectID)
		}
		if !zonegeometry.IsFinite(plan.Position) {
			return fmt.Errorf("restorePosition[%d]: invalid", plan.ObjectID)
		}
		if snapshot.IsPerceptionOffsetCached && !zonegeometry.IsFinite(snapshot.PerceptionOffset) {
			return fmt.Errorf("restorePerception[%d]: invalid", plan.ObjectID)
		}
		if !zonegeometry.IsFinite(snapshot.OrbitDirection) {
			return fmt.Errorf("restoreOrbit[%d]: invalid", plan.ObjectID)
		}
		if !zonegeometry.IsFiniteScalar(snapshot.Navigation.Radius) || snapshot.Navigation.Radius < 0 {
			return fmt.Errorf("restoreNavigation[%d]: invalid radius", plan.ObjectID)
		}
		maximumHitPoint := plan.NPCProfile.HitPoint
		if snapshot.HitPoint < 0 || snapshot.HitPoint > maximumHitPoint ||
			math.IsNaN(float64(snapshot.HitPoint)) ||
			math.IsInf(float64(snapshot.HitPoint), 0) {
			return fmt.Errorf("restoreHealth[%d]: invalid", plan.ObjectID)
		}
		if snapshot.ManaPoint < 0 || math.IsNaN(float64(snapshot.ManaPoint)) ||
			math.IsInf(float64(snapshot.ManaPoint), 0) {
			return fmt.Errorf("restoreMana[%d]: invalid", plan.ObjectID)
		}
		isDefeated := snapshot.IsDefeated || snapshot.HitPoint == 0
		isNavigationCollisionEnabled := !isDefeated || IsGraviticRemnant(plan) || IsWarpTotem(plan) ||
			IsVerdanthTotem(plan) || CryosACRemnantNoun(plan) != ""
		if plan.IsFixture && plan.IsPlacementKnown && isDefeated && !snapshot.IsNavigationCollisionEnabled {
			isNavigationCollisionEnabled = false
		}
		mutation := snapshot.Mutation
		if mutation == (MutationState{}) {
			// Older checkpoints predate this actor-life identity. Empty state
			// has no accepted event or target identity that could be relabeled.
			mutation.Generation = 1
		} else if mutation.Generation == 0 {
			return fmt.Errorf("restoreMutationLife[%d]: zero generation", plan.ObjectID)
		}
		restored := Snapshot{
			AdditionalKit: RestoreAdditionalKit(snapshot.AdditionalKit),
			// Consumed one-time abilities belong to the actor's saved life,
			// even though active combat actions and modifiers restart idle.
			ReviveCount:                  snapshot.ReviveCount,
			IsCorruptorStageTwo:          snapshot.IsCorruptorStageTwo,
			IsSelfResurrectionTriggered:  snapshot.IsSelfResurrectionTriggered,
			IsAffixResurrectionTriggered: snapshot.IsAffixResurrectionTriggered,
			IsShieldTriggered:            snapshot.IsShieldTriggered,
			IsTurtleTriggered:            snapshot.IsTurtleTriggered,
			IsNashiraPassiveActive:       snapshot.IsNashiraPassiveActive && !isDefeated,
			NashiraFiendOwnerObjectID:    snapshot.NashiraFiendOwnerObjectID,
			NashiraFiendCasterObjectID:   snapshot.NashiraFiendCasterObjectID,
			GraphState:                   snapshot.GraphState,
			Navigation:                   snapshot.Navigation,
			PerceptionOffset:             snapshot.PerceptionOffset,
			OrbitDirection:               snapshot.OrbitDirection,
			IsPerceptionOffsetCached:     snapshot.IsPerceptionOffsetCached,
			threats:                      slices.Clone(snapshot.threats),
			IsInitialAggroSet:            snapshot.IsInitialAggroSet,
			IsFirstActionStarted:         snapshot.IsFirstActionStarted,
			introduction:                 snapshot.introduction,
			Mutation:                     mutation,
			InitialAggroAnimationFlag:    snapshot.InitialAggroAnimationFlag,
			Plan:                         plan, Origin: snapshot.Origin, Facing: snapshot.Facing,
			Faction:  FactionNonPlayerAligned,
			HitPoint: snapshot.HitPoint, ManaPoint: snapshot.ManaPoint,
			IsDefeated: isDefeated, IsPublished: snapshot.IsPublished,
			IsSpawnStealthActive:            isSpawnStealthedPlan(plan) && !isDefeated,
			IsNavigationCollisionEnabled:    isNavigationCollisionEnabled,
			IsInvisibleToSecurityTeleporter: plan.IsIntroductionHidden && !isDefeated,
			status:                          s.initialStatus(plan),
		}
		if restored.ReviveCount == 0 {
			// Older checkpoints only identify the first revive from each source.
			if snapshot.IsSelfResurrectionTriggered {
				restored.ReviveCount++
			}
			if snapshot.IsAffixResurrectionTriggered {
				restored.ReviveCount++
			}
		}
		if restored.IsPublished && !restored.IsDefeated {
			restored.startBirthPassives(time.Now())
		}
		// Saved checkpoints don't restore pending corpse deletion callbacks.
		restored.status.isAffixAuraSourceRetired = isDefeated
		if isDefeated && IsDrainerDeath(snapshot) {
			// Checkpoint restore discards in-flight callbacks. A saved delayed
			// explosion must not become a permanent corpse without its timer.
			restored.IsPublished = false
		}
		err = restoreMutationGrowth(&restored)
		if err != nil {
			return fmt.Errorf("restoreMutationGrowth[%d]: %w", plan.ObjectID, err)
		}
		if restored.Facing.Length() <= 0 || !zonegeometry.IsFinite(restored.Facing) {
			restored.Facing = plan.InitialFacing()
		}
		prepareSubsequentAggro(&restored)
		s.objectIDs = append(s.objectIDs, plan.ObjectID)
		s.npcs[plan.ObjectID] = restored
		s.indexAttributeMirrorLocked(plan)
		for _, threat := range restored.threats {
			s.trackAttacker(plan.ObjectID, threat.ObjectID)
		}
	}
	slices.Sort(s.objectIDs)
	return nil
}

func rewardSpawnPlans(plans []SpawnPlan) []SpawnPlan {
	rewarded := make([]SpawnPlan, len(plans))
	copy(rewarded, plans)
	for index := range rewarded {
		plan := &rewarded[index]
		if plan.IsExperienceSuppressed {
			plan.Experience = 0
			continue
		}
		if plan.Experience != 0 || plan.IsFixture ||
			plan.NPCProfile.IsPlayerPet ||
			plan.NPCProfile.ChallengeValue <= 0 {
			continue
		}
		challenge := uint64(plan.NPCProfile.ChallengeValue)
		experience := challenge * 2
		if experience > math.MaxUint32 {
			experience = math.MaxUint32
		}
		plan.Experience = uint32(experience)
	}
	return rewarded
}

func isSpawnStealthedPlan(plan SpawnPlan) bool {
	if plan.Introduction == SpawnIntroductionFloorWarp {
		return false
	}
	profile, isFound := ActionProfileForPlan(plan)
	return isFound && profile.IsSpawnStealthed
}

func (s *Session) initialStatus(plan SpawnPlan) status {
	initial := s.initialShieldStatus(plan)
	if plan.HasAffixModifier(carapaceModifierName) {
		initial.carapaceDamageMaximum = carapaceHitLimit(s.affixDifficulty)
	}
	return initial
}

func (s *Session) initialShieldStatus(plan SpawnPlan) status {
	if plan.HasAffixModifier(ShieldedModifierName) {
		return shieldedStatus(plan, s.affixDifficulty, s.affixPlayerCount)
	}
	profile, isFound := ActionProfileForPlan(plan)
	if !isFound || profile.PassiveAbsorptionShield <= 0 ||
		profile.PassiveAbsorptionShieldRecharge <= 0 {
		return status{}
	}
	amount := profile.PassiveAbsorptionShield
	isDynosphereShield := profile.AbilityName == "CitadelBasicShield_Melee"
	if isDynosphereShield {
		multiplier := s.passiveHealthMultiplier
		if multiplier <= 0 {
			multiplier = 1
		}
		playerCount := max(uint16(1), s.passiveParticipantCount)
		amount *= multiplier * (1 + float32(playerCount-1)*0.5)
	}
	return status{
		absorptionShieldAmount:   amount,
		absorptionShieldMaximum:  amount,
		absorptionShieldRecharge: profile.PassiveAbsorptionShieldRecharge,
		isDynosphereShield:       isDynosphereShield,
	}
}

func (s *Session) RevealSpawnStealth(objectID uint32) (bool, error) {
	if s == nil || objectID == 0 {
		return false, errors.New("invalid npc stealth")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return false, nil
	}
	if !npc.IsSpawnStealthActive {
		return false, nil
	}
	npc.IsSpawnStealthActive = false
	s.npcs[objectID] = npc
	return true, nil
}

func (s *Session) CanAddDormant(plans []SpawnPlan) error {
	if s == nil {
		return errors.New("nil npc session")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.canAdd(plans)
}

func (s *Session) ConfigureShieldedAffix(
	plans []SpawnPlan, difficulty uint32, playerCount uint32,
) error {
	if s == nil || difficulty == 0 || playerCount == 0 {
		return errors.New("shielded affix configuration invalid")
	}
	shield := shieldedStatus(SpawnPlan{}, difficulty, playerCount)
	if !zonegeometry.IsFinitePositiveScalar(shield.absorptionShieldMaximum) {
		return errors.New("shielded affix amount invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, plan := range plans {
		if !plan.HasAffixModifier(ShieldedModifierName) {
			continue
		}
		npc, isFound := s.npcs[plan.ObjectID]
		if !isFound {
			return fmt.Errorf("shieldedAffixMissing: %d", plan.ObjectID)
		}
		if npc.IsDefeated {
			continue
		}
		shield = shieldedStatus(plan, difficulty, playerCount)
		// Admission may already have initialized the shield. Preserve a live
		// depletion/recharge instead of refreshing it during configuration.
		if npc.status.absorptionShieldMaximum <= 0 {
			npc.status.absorptionShieldAmount = shield.absorptionShieldAmount
		}
		npc.status.absorptionShieldMaximum = shield.absorptionShieldMaximum
		npc.status.absorptionShieldRecharge = shield.absorptionShieldRecharge
		s.npcs[plan.ObjectID] = npc
	}
	return nil
}

func (s *Session) ConfigureCarapaceAffix(
	plans []SpawnPlan, difficulty uint32,
) error {
	if s == nil || difficulty == 0 {
		return errors.New("carapace affix configuration invalid")
	}
	damageMaximum := carapaceHitLimit(difficulty)
	if !zonegeometry.IsFinitePositiveScalar(damageMaximum) {
		return errors.New("carapace affix damage invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, plan := range plans {
		if !plan.HasAffixModifier(carapaceModifierName) {
			continue
		}
		npc, isFound := s.npcs[plan.ObjectID]
		if !isFound || !npc.IsPublished {
			return fmt.Errorf("carapaceAffixMissing: %d", plan.ObjectID)
		}
		if npc.IsDefeated {
			continue
		}
		npc.status.carapaceDamageMaximum = damageMaximum
		s.npcs[plan.ObjectID] = npc
	}
	return nil
}

func (s *Session) canAdd(plans []SpawnPlan) error {
	if s == nil {
		return errors.New("nil npc session")
	}
	if s.objectIDLimit <= 1 ||
		!zonegeometry.IsFinitePositiveScalar(s.aggroRadius) {
		return errors.New("invalid npc session policy")
	}
	if len(plans) == 0 {
		return errors.New("empty npc plans")
	}
	seenObjectIDs := make(map[uint32]bool, len(plans))
	for index, plan := range plans {
		err := ValidateSpawnPlan(plan, s.objectIDLimit)
		if err != nil {
			return fmt.Errorf("planValidate[%d]: %w", index, err)
		}
		actorNavigation, navigationErr := s.navigationForPlan(plan)
		if navigationErr != nil {
			return fmt.Errorf("planNavigation[%d]: %w", index, navigationErr)
		}
		if actorNavigation.IsPresent && s.navigationMesh == nil {
			return fmt.Errorf("planMesh[%d]: unavailable", index)
		}
		if seenObjectIDs[plan.ObjectID] || s.npcs[plan.ObjectID].Plan.ObjectID != 0 {
			return fmt.Errorf("planDuplicate[%d]: %d", index, plan.ObjectID)
		}
		if plan.OwnerObjectID == plan.ObjectID {
			return fmt.Errorf("planOwner[%d]: self-owned", index)
		}
		seenObjectIDs[plan.ObjectID] = true
	}
	return nil
}

func (s *Session) AcquireNearby(
	position game.Vec3, targetObjectID uint32, playerFootprintRadius float32,
) ([]Snapshot, error) {
	return s.AcquireTargets([]Target{{
		ObjectID: targetObjectID, Position: position,
		FootprintRadius: playerFootprintRadius,
		Faction:         FactionPlayerAligned, IsAlive: true,
	}}, false)
}

func (s *Session) AcquireReadyNearby(
	position game.Vec3, targetObjectID uint32, playerFootprintRadius float32,
) ([]Snapshot, error) {
	return s.AcquireTargets([]Target{{
		ObjectID: targetObjectID, Position: position,
		FootprintRadius: playerFootprintRadius,
		Faction:         FactionPlayerAligned, IsAlive: true,
	}}, true)
}

func (s *Session) AcquireTargets(
	targets []Target, isCurrentTargetIncluded bool,
) ([]Snapshot, error) {
	acquired, err := s.acquireTargets(targets, isCurrentTargetIncluded, 0, false, bossWaveTargets{})
	if err != nil {
		return nil, fmt.Errorf("targetsAcquire: %w", err)
	}
	return acquired, nil
}

// ReacquireBossTarget resumes an already engaged boss without requiring hero input.
func (e *Session) ReacquireBossTarget(objectID uint32, targets []Target) ([]Snapshot, error) {
	if objectID == 0 {
		return nil, errors.New("boss target object unavailable")
	}
	acquired, err := e.acquireTargets(targets, true, objectID, true, bossWaveTargets{})
	if err != nil {
		return nil, fmt.Errorf("bossAcquire: %w", err)
	}
	return acquired, nil
}

func (e *Session) AcquireWanderTarget(objectID uint32, targets []Target) (bool, error) {
	if objectID == 0 {
		return false, errors.New("wander object unavailable")
	}
	acquired, err := e.acquireTargets(targets, false, objectID, false, bossWaveTargets{})
	if err != nil {
		return false, fmt.Errorf("wanderAcquire: %w", err)
	}
	return len(acquired) != 0, nil
}

type bossWaveTargets struct {
	addIDs []uint32
	heroes []Target
}

// RefreshTargets lets boss waves resume pursuit after a hero swap clears their target.
func (e *Session) RefreshTargets(targets, heroes []Target, addIDs []uint32) ([]Snapshot, error) {
	acquired, err := e.acquireTargets(targets, true, 0, false, bossWaveTargets{addIDs: addIDs, heroes: heroes})
	if err != nil {
		return nil, fmt.Errorf("targetRefresh: %w", err)
	}
	return acquired, nil
}

func (s *Session) acquireTargets(
	targets []Target, isCurrentTargetIncluded bool, sourceID uint32, isBossRecovery bool,
	wave bossWaveTargets,
) ([]Snapshot, error) {
	if s == nil {
		return nil, errors.New("nil npc session")
	}
	if len(targets) == 0 {
		return nil, nil
	}
	for index, target := range targets {
		if target.ObjectID == 0 || !zonegeometry.IsFinite(target.Position) ||
			math.IsNaN(float64(target.FootprintRadius)) ||
			math.IsInf(float64(target.FootprintRadius), 0) ||
			target.FootprintRadius < 0 ||
			target.Faction == FactionUnknown {
			return nil, fmt.Errorf("npcAcquireTarget[%d]: invalid", index)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	acquired := make([]Snapshot, 0)
	objectIDs := s.objectIDs
	if sourceID != 0 {
		objectIDs = []uint32{sourceID}
	}
	for _, objectID := range objectIDs {
		npc := s.npcs[objectID]
		if isBossRecovery && (!npc.Plan.IsBoss || !npc.IsFirstActionStarted) {
			continue
		}
		if npc.IsDefeated || !npc.IsPublished || npc.IsBirthPending || npc.birthOwner.UserID != 0 || !npc.IsScenarioAIEnabled() ||
			npc.Plan.IsFixture {
			continue
		}
		npc = s.recordAggroContactsLocked(npc, targets, 0)
		if npc.IsActionStarted || npc.TargetObjectID != 0 && !isCurrentTargetIncluded {
			continue
		}
		if npc.TargetObjectID != 0 && now.Before(npc.status.tauntExpiresAt) {
			continue
		}
		selected := s.selectAcquisitionTarget(npc, targets, 0, isBossRecovery)
		if selected.ObjectID == 0 && npc.TargetObjectID == 0 && slices.Contains(wave.addIDs, objectID) {
			selected = s.selectAcquisitionTarget(npc, wave.heroes, 0, true)
		}
		if selected.ObjectID == 0 {
			if npc.TargetObjectID != 0 && IsHerbipod(npc.Plan) {
				for _, target := range targets {
					if target.ObjectID == npc.TargetObjectID && !isHerbipodTargetReachable(npc, target) {
						released := s.releaseHerbipodTargetLocked(npc)
						acquired = append(acquired, released)
						break
					}
				}
			}
			continue
		}
		npc.TargetObjectID = selected.ObjectID
		npc.TargetFaction = selected.Faction
		npc.TargetOwner = selected.Owner
		npc.IsInvisibleToSecurityTeleporter = false
		s.npcs[objectID] = npc
		acquired = append(acquired, npc)
	}
	return acquired, nil
}

func (s *Session) AcquireTarget(
	objectID uint32, targetObjectID uint32,
) (Snapshot, bool, error) {
	npc, isAdded, err := s.AlertObject(objectID, targetObjectID)
	if err != nil {
		return Snapshot{}, false, fmt.Errorf("targetAlert: %w", err)
	}
	return npc, isAdded && npc.TargetObjectID == targetObjectID, nil
}

func (s *Session) Retarget(objectID uint32, target Target) (Snapshot, bool, error) {
	npc, isAcquired, err := s.retarget(objectID, target, false)
	if err != nil {
		return Snapshot{}, false, fmt.Errorf("targetReplace: %w", err)
	}
	return npc, isAcquired, nil
}

func (e *Session) WakeDamagedRaytheoid(objectID uint32, target Target) (Snapshot, bool, error) {
	npc, isAcquired, err := e.retarget(objectID, target, true)
	if err != nil {
		return Snapshot{}, false, fmt.Errorf("damageWake: %w", err)
	}
	return npc, isAcquired, nil
}

func (s *Session) retarget(objectID uint32, target Target, isDamageWake bool) (Snapshot, bool, error) {
	if s == nil || objectID == 0 || target.ObjectID == 0 || !target.IsAlive ||
		target.Faction == FactionUnknown ||
		!zonegeometry.IsFinite(target.Position) || target.FootprintRadius < 0 ||
		math.IsNaN(float64(target.FootprintRadius)) ||
		math.IsInf(float64(target.FootprintRadius), 0) {
		return Snapshot{}, false, errors.New("npc target replacement invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated || !npc.IsPublished || npc.HitPoint <= 0 ||
		!npc.IsScenarioAIEnabled() || npc.Plan.IsFixture || npc.Faction == target.Faction {
		return npc, false, nil
	}
	if isDamageWake && (nounSpecies(npc.Plan.NounName) != "zelemspecialthree" ||
		npc.IsBirthPending || npc.TargetObjectID != 0 || npc.IsActionStarted) {
		return Snapshot{}, false, nil
	}
	if npc.TargetObjectID != target.ObjectID && time.Now().Before(npc.status.tauntExpiresAt) {
		return npc, false, nil
	}
	npc.TargetObjectID = target.ObjectID
	npc.TargetFaction = target.Faction
	npc.TargetOwner = target.Owner
	npc.IsInvisibleToSecurityTeleporter = false
	s.npcs[objectID] = npc
	return npc, true, nil
}

func (s *Session) StartAction(
	objectID uint32, owner ActionOwner, targetObjectID uint32,
) (Snapshot, bool, bool, error) {
	actor, isStarted, isFirst, err := s.startAction(objectID, owner, targetObjectID, "")
	if err != nil {
		return Snapshot{}, false, false, fmt.Errorf("actionStart: %w", err)
	}
	return actor, isStarted, isFirst, nil
}

func (s *Session) startAction(
	objectID uint32, owner ActionOwner, targetObjectID uint32, controlID string,
) (Snapshot, bool, bool, error) {
	if s == nil || objectID == 0 || owner.UserID == 0 ||
		owner.PeerGeneration == 0 || targetObjectID == 0 {
		return Snapshot{}, false, false, errors.New("npc action start invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated || !npc.IsPublished || npc.HitPoint <= 0 {
		return Snapshot{}, false, false, fmt.Errorf("npcActionMissing: %d", objectID)
	}
	if npc.IsBirthPending || (npc.birthOwner.UserID != 0 && npc.birthOwner != owner) {
		return npc, false, false, nil
	}
	if npc.IsNashiraSplitActive(time.Now()) {
		return npc, false, false, nil
	}
	if !admitScenarioAction(npc, controlID) {
		return npc, false, false, nil
	}
	if npc.TargetObjectID != 0 && npc.TargetObjectID != targetObjectID {
		return npc, false, false, nil
	}
	if isMutationAgent(npc.Plan) || npc.IsMutationTransforming() || npc.IsActionStarted || npc.IsOrcusFollowing || npc.cinematic.isPending || time.Now().Before(npc.cinematic.intangibleUntil) || time.Now().Before(npc.actionRetryAt) {
		return npc, false, false, nil
	}
	if !npc.IsFirstActionStarted {
		npc.Plan.IsFirstAlert = npc.InitialAggroAnimationFlag == npcFirstAlertFlag
		plan, err := s.prepareFirstAggro(npc.Plan)
		if err != nil {
			return Snapshot{}, false, false, fmt.Errorf("actionAggro: %w", err)
		}
		npc.Plan = plan
	}
	if npc.Plan.IsSubsequentAggroPending && npc.introduction.isComplete {
		// A fresh idle-to-combat reaction replaces the completed entrance once.
		// Canceled reactions retain their partial timeline for the next driver.
		npc.introduction = introductionTimeline{}
	}
	if npc.TargetObjectID == 0 {
		npc.TargetObjectID = targetObjectID
		npc.TargetFaction = FactionPlayerAligned
	}
	npc.ActionGeneration++
	if npc.ActionGeneration == 0 {
		npc.ActionGeneration = 1
	}
	npc.IsActionStarted = true
	// A canceled delayed entrance must retry its reveal on the next action.
	isFirstAction := !npc.IsFirstActionStarted || npc.Plan.IsIntroductionHidden || npc.IsIntroductionPending() || npc.Plan.IsSubsequentAggroPending
	if isFirstAction && npc.introduction.startedAt.IsZero() && npc.Plan.Introduction != SpawnIntroductionFloorWarp {
		profile, isProfileKnown := ActionProfileForPlan(npc.Plan)
		if isProfileKnown && profile.FirstAggroRevealDelay > 0 {
			npc.Plan.IsIntroductionHidden = true
		}
	}
	npc.IsFirstActionStarted = true
	npc.birthOwner = ActionOwner{}
	npc.ActionOwner = owner
	markScenarioAction(&npc, controlID)
	s.npcs[objectID] = npc
	return npc, true, isFirstAction, nil
}

// SupersedeAction preserves the current owner and target while retiring delayed
// callbacks from the previous ability. Exclusive phases start a new generation.
func (e *Session) SupersedeAction(objectID uint32, actionGeneration uint64) (Snapshot, bool) {
	if e == nil || objectID == 0 || actionGeneration == 0 {
		return Snapshot{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	npc, isFound := e.npcs[objectID]
	if !isFound || npc.IsDefeated || !npc.IsActionStarted || npc.ActionGeneration != actionGeneration {
		return Snapshot{}, false
	}
	npc.ActionGeneration++
	if npc.ActionGeneration == 0 {
		npc.ActionGeneration = 1
	}
	e.npcs[objectID] = npc
	return npc, true
}

func (s *Session) ResetAction(objectID uint32) bool {
	if s == nil || objectID == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || !npc.IsActionStarted {
		return false
	}
	npc.IsActionStarted = false
	npc.ActionOwner = ActionOwner{}
	s.npcs[objectID] = npc
	return true
}

func (s *Session) ReleaseAction(objectID uint32, owner ActionOwner) bool {
	if s == nil || objectID == 0 || owner.UserID == 0 || owner.PeerGeneration == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || !npc.IsActionStarted || npc.ActionOwner != owner {
		return false
	}
	npc.IsActionStarted = false
	npc.ActionOwner = ActionOwner{}
	s.npcs[objectID] = npc
	return true
}

func (s *Session) ReleaseActionGeneration(
	objectID uint32, owner ActionOwner, actionGeneration uint64,
) bool {
	return s.releaseActionGeneration(objectID, owner, actionGeneration, time.Time{})
}

// ReleaseBlockedPursuit preserves a short idle period before the normal action
// planner retries, including any ranged or secondary ability it may choose.
func (e *Session) ReleaseBlockedPursuit(objectID uint32, owner ActionOwner, actionGeneration uint64, retryAt time.Time) bool {
	return e.releaseActionGeneration(objectID, owner, actionGeneration, retryAt)
}

func (e *Session) releaseActionGeneration(objectID uint32, owner ActionOwner, actionGeneration uint64, retryAt time.Time) bool {
	if e == nil || objectID == 0 || owner.UserID == 0 ||
		owner.PeerGeneration == 0 || actionGeneration == 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	npc, isFound := e.npcs[objectID]
	if !isFound || !npc.IsActionStarted || npc.ActionOwner != owner ||
		npc.ActionGeneration != actionGeneration {
		return false
	}
	npc.IsActionStarted = false
	npc.ActionOwner = ActionOwner{}
	npc.actionRetryAt = retryAt
	e.npcs[objectID] = npc
	return true
}

func (s *Session) ReleaseActions(owner ActionOwner) []Snapshot {
	if s == nil || owner.UserID == 0 || owner.PeerGeneration == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	released := make([]Snapshot, 0)
	for _, objectID := range s.objectIDs {
		npc := s.npcs[objectID]
		run := npc.combatIdle.run
		if run.Owner == owner && isCombatIdleRunStored(npc, run) {
			clearCombatIdleMovementBuff(&npc, run)
			npc.combatIdle.run = CombatIdleRun{}
			s.npcs[objectID] = npc
		}
		if npc.targetTooFar.run.Owner == owner {
			npc.targetTooFar.run = TargetTooFarRun{}
			s.npcs[objectID] = npc
		}
		if npc.IsDefeated || !npc.IsActionStarted ||
			npc.ActionOwner != owner {
			continue
		}
		npc.IsActionStarted = false
		npc.ActionOwner = ActionOwner{}
		if npc.IsOrcusFollowing {
			npc.IsOrcusFollowing = false
			npc.IsNavigationCollisionEnabled = true
		}
		s.npcs[objectID] = npc
		released = append(released, npc)
	}
	return released
}

func (s *Session) RollbackAdd(plans []SpawnPlan) error {
	if s == nil || len(plans) == 0 {
		return errors.New("rollback npc add: invalid batch")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(plans) > len(s.objectIDs) {
		return errors.New("rollback npc add: invalid batch")
	}
	firstIndex := len(s.objectIDs) - len(plans)
	for index, plan := range plans {
		objectID := s.objectIDs[firstIndex+index]
		npc, isFound := s.npcs[objectID]
		if objectID != plan.ObjectID || !isFound || npc.Plan.ObjectID != plan.ObjectID ||
			npc.IsDefeated || npc.HitPoint != plan.SpawnHitPoint() {
			return fmt.Errorf("rollback npc add[%d]: changed", index)
		}
	}
	for _, plan := range plans {
		s.recordScenarioFixtureRollback(plan)
		s.untrackAttackers(s.npcs[plan.ObjectID])
		delete(s.npcs, plan.ObjectID)
	}
	s.objectIDs = s.objectIDs[:firstIndex]
	return nil
}

// Despawn retires retained encounter objects without awarding damage, loot, or
// encounter progress. The snapshots remain addressable for late scheduled
// packets, but no longer participate in targeting or live-NPC queries.
func (s *Session) Despawn(objectIDs []uint32) error {
	if s == nil || len(objectIDs) == 0 {
		return errors.New("despawn npc: invalid batch")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for index, objectID := range objectIDs {
		npc, isFound := s.npcs[objectID]
		if !isFound {
			continue
		}
		if !npc.Plan.IsEncounterAuxiliary {
			return fmt.Errorf("despawn npc[%d]: not encounter auxiliary", index)
		}
	}
	for _, objectID := range objectIDs {
		npc, isFound := s.npcs[objectID]
		if !isFound {
			continue
		}
		npc.HitPoint = 0
		npc.IsDefeated = true
		npc.status.isAffixAuraSourceRetired = true
		stopMutationLife(&npc, time.Now())
		s.deactivateNashiraPassive(&npc)
		npc.TargetObjectID = 0
		npc.TargetFaction = FactionUnknown
		npc.TargetOwner = ActionOwner{}
		npc.IsActionStarted = false
		npc.ActionOwner = ActionOwner{}
		s.npcs[objectID] = npc
	}
	return nil
}

// ReleaseHerbipodTarget drops an unreachable target without erasing its threat history.
func (e *Session) ReleaseHerbipodTarget(action FirstActionPlan) (Snapshot, bool) {
	if !action.IsPursuitNeeded || action.Profile.AbilityName != "HomingSwarm" || action.Profile.MovementSpeed > 0 {
		return Snapshot{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	npc, isFound := e.npcs[action.ObjectID]
	if !isFound || npc.IsDefeated || npc.IsActionStarted || npc.TargetObjectID != action.TargetObjectID ||
		!IsHerbipod(npc.Plan) || time.Now().Before(npc.status.tauntExpiresAt) ||
		action.ActionGeneration != 0 && action.ActionGeneration != npc.ActionGeneration {
		return Snapshot{}, false
	}
	return e.releaseHerbipodTargetLocked(npc), true
}

func (e *Session) releaseHerbipodTargetLocked(npc Snapshot) Snapshot {
	queueSubsequentAggro(&npc)
	npc.TargetObjectID = 0
	npc.TargetFaction = FactionUnknown
	npc.TargetOwner = ActionOwner{}
	e.npcs[npc.Plan.ObjectID] = npc
	return npc
}

func (s *Session) ReleaseTarget(targetObjectID uint32) ([]Snapshot, error) {
	released, err := s.releaseTarget(targetObjectID, false)
	if err != nil {
		return nil, fmt.Errorf("targetRelease: %w", err)
	}
	return released, nil
}

func (s *Session) ReleaseConcealedTarget(targetObjectID uint32) ([]Snapshot, error) {
	released, err := s.releaseTarget(targetObjectID, true)
	if err != nil {
		return nil, fmt.Errorf("concealedTargetRelease: %w", err)
	}
	return released, nil
}

func (s *Session) releaseTarget(targetObjectID uint32, isConcealed bool) ([]Snapshot, error) {
	if s == nil {
		return nil, errors.New("nil NPC session")
	}
	if targetObjectID == 0 {
		return nil, errors.New("zero target object")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	released := make([]Snapshot, 0)
	for _, objectID := range s.objectIDs {
		npc := s.npcs[objectID]
		if npc.IsDefeated || npc.Plan.IsFixture ||
			npc.TargetObjectID != targetObjectID || isConcealed && npc.CanDetectStealth() {
			continue
		}
		previous := npc
		queueSubsequentAggro(&npc)
		npc.TargetObjectID = 0
		npc.TargetFaction = FactionUnknown
		npc.TargetOwner = ActionOwner{}
		npc.IsActionStarted = false
		npc.ActionOwner = ActionOwner{}
		s.npcs[objectID] = npc
		released = append(released, previous)
	}
	return released, nil
}

func (s *Session) ReplaceTarget(
	targetObjectID uint32, targets []Target,
) ([]Snapshot, error) {
	if s == nil {
		return nil, errors.New("nil npc session")
	}
	if targetObjectID == 0 {
		return nil, errors.New("zero target object")
	}
	for index, target := range targets {
		if target.ObjectID == 0 || !zonegeometry.IsFinite(target.Position) ||
			math.IsNaN(float64(target.FootprintRadius)) ||
			math.IsInf(float64(target.FootprintRadius), 0) ||
			target.FootprintRadius < 0 ||
			target.Faction == FactionUnknown {
			return nil, fmt.Errorf("npcReplaceTarget[%d]: invalid", index)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	released := make([]Snapshot, 0)
	for _, objectID := range s.objectIDs {
		npc := s.npcs[objectID]
		if npc.IsDefeated || npc.Plan.IsFixture ||
			npc.TargetObjectID != targetObjectID {
			continue
		}
		npc = s.recordAggroContactsLocked(npc, targets, targetObjectID)
		selected := s.selectAcquisitionTarget(npc, targets, targetObjectID, false)
		if selected.ObjectID != 0 {
			npc.TargetObjectID = selected.ObjectID
			npc.TargetFaction = selected.Faction
			npc.TargetOwner = selected.Owner
			s.npcs[objectID] = npc
			continue
		}
		queueSubsequentAggro(&npc)
		npc.TargetObjectID = 0
		npc.TargetFaction = FactionUnknown
		npc.TargetOwner = ActionOwner{}
		npc.IsActionStarted = false
		npc.ActionOwner = ActionOwner{}
		s.npcs[objectID] = npc
		released = append(released, npc)
	}
	return released, nil
}

func (s *Session) ForceTargetInRadius(
	target Target, radius float32,
) ([]Snapshot, error) {
	if s == nil {
		return nil, errors.New("nil npc session")
	}
	if target.ObjectID == 0 || !target.IsAlive ||
		!zonegeometry.IsFinite(target.Position) || target.Faction == FactionUnknown ||
		math.IsNaN(float64(radius)) || math.IsInf(float64(radius), 0) || radius <= 0 {
		return nil, errors.New("npc forced target invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	acquired := make([]Snapshot, 0)
	for _, objectID := range s.objectIDs {
		npc := s.npcs[objectID]
		if npc.IsDefeated || npc.Plan.IsFixture || npc.Faction == target.Faction {
			continue
		}
		distance := radius + target.FootprintRadius +
			max(float32(0), npc.Plan.NPCProfile.FootprintRadius)
		if npc.Plan.Position.Sub(target.Position).Length() > distance {
			continue
		}
		npc.TargetObjectID = target.ObjectID
		npc.TargetFaction = target.Faction
		npc.TargetOwner = target.Owner
		npc.IsActionStarted = false
		npc.ActionOwner = ActionOwner{}
		s.npcs[objectID] = npc
		acquired = append(acquired, npc)
	}
	return acquired, nil
}

func (s *Session) ReturnHome(objectIDs []uint32) []Snapshot {
	if s == nil || len(objectIDs) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	returning := make([]Snapshot, 0, len(objectIDs))
	for _, objectID := range objectIDs {
		npc, isFound := s.npcs[objectID]
		if !isFound || npc.IsDefeated || npc.Plan.IsFixture {
			continue
		}
		npc.Plan.Position = npc.Origin
		queueSubsequentAggro(&npc)
		npc.TargetObjectID = 0
		npc.TargetFaction = FactionUnknown
		npc.TargetOwner = ActionOwner{}
		npc.IsActionStarted = false
		npc.ActionOwner = ActionOwner{}
		s.npcs[objectID] = npc
		returning = append(returning, npc)
	}
	return returning
}

func (s *Session) RestartTarget(targetObjectID uint32) ([]Snapshot, error) {
	if s == nil {
		return nil, errors.New("nil npc session")
	}
	if targetObjectID == 0 {
		return nil, errors.New("zero target object")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	restarted := make([]Snapshot, 0)
	for _, objectID := range s.objectIDs {
		npc := s.npcs[objectID]
		if npc.IsDefeated || npc.Plan.IsFixture ||
			npc.TargetObjectID != targetObjectID {
			continue
		}
		npc.IsActionStarted = false
		npc.ActionOwner = ActionOwner{}
		s.npcs[objectID] = npc
		restarted = append(restarted, npc)
	}
	return restarted, nil
}

func (s *Session) ClearTargets() error {
	if s == nil {
		return errors.New("nil NPC session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, objectID := range s.objectIDs {
		npc := s.npcs[objectID]
		if npc.IsDefeated || npc.Plan.IsFixture {
			continue
		}
		queueSubsequentAggro(&npc)
		npc.TargetObjectID = 0
		npc.TargetFaction = FactionUnknown
		npc.TargetOwner = ActionOwner{}
		npc.IsActionStarted = false
		npc.ActionOwner = ActionOwner{}
		s.npcs[objectID] = npc
	}
	return nil
}

func (s *Session) Damage(
	sourceObjectID uint32, targetObjectID uint32, damage float32,
	damageSource ...uint32,
) (DamageResult, error) {
	return s.damage(sourceObjectID, targetObjectID, damage, nil, false, false, damageSource)
}

func (s *Session) DamageOverTime(
	sourceObjectID uint32, targetObjectID uint32, damage float32,
	damageSource ...uint32,
) (DamageResult, error) {
	return s.damage(sourceObjectID, targetObjectID, damage, nil, false, true, damageSource)
}

func (s *Session) DamageFromPosition(
	sourceObjectID uint32, targetObjectID uint32, damage float32,
	sourcePosition game.Vec3, damageSource ...uint32,
) (DamageResult, error) {
	if !zonegeometry.IsFinite(sourcePosition) {
		return DamageResult{}, errors.New("invalid npc damage source position")
	}
	return s.damage(
		sourceObjectID, targetObjectID, damage, &sourcePosition, false, false,
		damageSource,
	)
}

func (s *Session) DamageAreaFromPosition(
	sourceObjectID uint32, targetObjectID uint32, damage float32,
	sourcePosition game.Vec3, damageSource ...uint32,
) (DamageResult, error) {
	if !zonegeometry.IsFinite(sourcePosition) {
		return DamageResult{}, errors.New("invalid npc area damage source position")
	}
	return s.damage(
		sourceObjectID, targetObjectID, damage, &sourcePosition, true, false,
		damageSource,
	)
}

func (s *Session) damage(
	sourceObjectID uint32, targetObjectID uint32, damage float32,
	sourcePosition *game.Vec3, isAreaAttack bool, isDamageOverTime bool,
	damageSource []uint32, metadata ...DamageMetadata,
) (DamageResult, error) {
	if s == nil {
		return DamageResult{}, errors.New("nil npc session")
	}
	if sourceObjectID == 0 || targetObjectID == 0 || math.IsNaN(float64(damage)) ||
		math.IsInf(float64(damage), 0) || damage <= 0 {
		return DamageResult{}, errors.New("invalid npc damage")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshAttributeMirrorsLocked()
	npc, isFound := s.npcs[targetObjectID]
	if !isFound {
		return DamageResult{}, fmt.Errorf("npcMissing: %d", targetObjectID)
	}
	if !npc.IsPublished {
		return DamageResult{}, fmt.Errorf("npcUnpublished: %d", targetObjectID)
	}
	if npc.IsBirthPending {
		return DamageResult{}, fmt.Errorf("npcBirthPending: %d", targetObjectID)
	}
	if npc.IsDefeated {
		return DamageResult{}, fmt.Errorf("npcDefeated: %d", targetObjectID)
	}
	meta := DamageMetadata{}
	if len(metadata) > 0 {
		meta = metadata[0]
	}
	// Build 103 spawns the Invincitron drone with SetIsTargetable(false).
	// Its owner can still retire it through the forced-defeat lifecycle.
	if !meta.isForcedDefeat && (npc.Plan.NPCProfile.IsNonCombatant ||
		npc.Plan.OwnerObjectID != 0 && strings.EqualFold(npc.Plan.NounName, "NomadDrone.Noun") &&
			!npc.Plan.NPCProfile.IsTargetable) {
		return DamageResult{
			ObjectID: targetObjectID, LocusID: npc.Plan.LocusID,
			MarkerSetName: npc.Plan.MarkerSetName, PreviousHealth: npc.HitPoint,
			HitPoint: npc.HitPoint, IsDamageImmune: true,
		}, nil
	}
	isAreaAttack = isAreaAttack || meta.DescriptorMask&8 != 0
	isDamageOverTime = isDamageOverTime || meta.DescriptorMask&4 != 0
	isKnockback := meta.DescriptorMask&0x400 != 0
	now := time.Now()
	landing := npc.Plan.Position
	npc = npc.sampleJump(now)
	var hitDirection game.Vec3
	if isKnockback && sourcePosition != nil {
		hitDirection = directionTo(*sourcePosition, npc.Plan.Position)
	}
	// Multi-target selection alone does not turn a melee/projectile strike
	// into a field. Preserve their frontal interception even in area plans.
	isFieldDamage := isAreaAttack && (meta.IsFieldDamage || meta.DescriptorMask&(1<<1|1<<7) == 0)
	if !meta.isForcedDefeat && (npc.Plan.IsIntroductionHidden || now.Before(npc.status.intangibleExpiresAt) || now.Before(npc.status.damageImmunityEnd) || now.Before(npc.cinematic.intangibleUntil) ||
		now.Before(npc.status.banishEnd()) || now.Before(npc.status.chargeProtectionEnd) ||
		(npc.IsTurtleActive && (len(damageSource) == 0 || damageSource[0] == 0)) ||
		(npc.IsShieldActive && isShieldDamageImmune(npc, sourcePosition, isFieldDamage, isDamageOverTime))) {
		return DamageResult{
			ObjectID: targetObjectID, LocusID: npc.Plan.LocusID,
			MarkerSetName: npc.Plan.MarkerSetName, PreviousHealth: npc.HitPoint,
			HitPoint: npc.HitPoint, IsDamageImmune: true,
		}, nil
	}
	isAbsorptionShieldRenewed := false
	if !meta.isForcedDefeat {
		isAbsorptionShieldRenewed = npc.renewAbsorptionShield(now)
	}
	actionProfile, isActionProfileFound := ActionProfileForPlan(npc.Plan)
	species := nounSpecies(npc.Plan.NounName)
	isPhysicalDamage := len(damageSource) == 0 || damageSource[0] == 0
	isEnergyDamage := len(damageSource) > 0 && damageSource[0] == 1
	if !meta.isForcedDefeat {
		damage = s.reduceDamage(npc, actionProfile, damage, sourcePosition,
			isPhysicalDamage, isEnergyDamage, isAreaAttack, now)
		// Build 103 0x9e26ef sums additive modifiers on each damage attribute.
		increase := npc.status.damageTakenIncrease
		if npc.Plan.OwnerObjectID != 0 && (isPhysicalDamage || isEnergyDamage) {
			rank := shadowBossRank(npc.Plan.NounName)
			if rank != 0 {
				increase += float32(4 - rank)
			}
		}
		if isPhysicalDamage {
			increase += npc.status.beastVulnerability.DamageIncrease(now)
			if now.Before(npc.status.curseExpiresAt) {
				increase += npc.status.curseDamage.PhysicalIncrease
			}
		}
		if isEnergyDamage {
			increase += npc.status.basicEnergyIncrease(now)
			increase += npc.status.energyVulnerabilityIncrease(now)
			if now.Before(npc.status.curseExpiresAt) {
				increase += npc.status.curseDamage.EnergyIncrease
			}
		}
		damage *= 1 + increase
		if isPhysicalDamage && damage > 0 && now.Before(npc.status.physicalVulnerabilityEnd) {
			damage += npc.status.physicalTakenFlat
		}
	}
	absorbedDamage := float32(0)
	if !meta.isForcedDefeat {
		if npc.status.carapaceDamageMaximum > 0 {
			damage = min(damage, npc.status.carapaceDamageMaximum)
		}
		absorbedDamage = min(damage, npc.status.absorptionShieldAmount)
	}
	if absorbedDamage > 0 {
		npc.status.absorptionShieldAmount -= absorbedDamage
		damage -= absorbedDamage
		if npc.status.absorptionShieldAmount <= 0 {
			npc.status.absorptionShieldAmount = 0
			npc.status.absorptionShieldReadyAt = now.Add(
				npc.status.absorptionShieldRecharge,
			)
		}
	}
	previousHealth := npc.HitPoint
	if meta.isForcedDefeat {
		damage = previousHealth
		absorbedDamage = 0
	}
	appliedDamage := min(damage, previousHealth)
	npc.HitPoint = max(0, previousHealth-appliedDamage)
	var corruptorTauntMask uint8
	if !meta.isForcedDefeat && appliedDamage > 0 {
		npc.recordRecentDamage(now, appliedDamage, isDamageOverTime)
		corruptorTauntMask = npc.advanceCorruptorDamageTaunts()
		if species == "zelemboss" {
			npc.status.polarisBlinkDamage += appliedDamage
		}
	}
	npc.IsDefeated = npc.HitPoint == 0
	markScenarioSelfDeath(&npc, sourceObjectID, targetObjectID, meta.isForcedDefeat)
	isSelfResurrectionStarted := npc.IsDefeated && npc.hasReviveLeft() && npc.stalkerResurrection.defeat(now, meta.isForcedDefeat)
	if isSelfResurrectionStarted {
		npc.IsSelfResurrectionTriggered = true
	}
	affixResurrectionFraction := float32(0)
	if !meta.isForcedDefeat && npc.IsDefeated && !isSelfResurrectionStarted {
		affixResurrectionFraction = s.affixResurrectionFraction(npc, now)
		if affixResurrectionFraction > 0 {
			isSelfResurrectionStarted = true
			npc.IsAffixResurrectionTriggered = true
			npc.IsAffixResurrectionPending = true
		}
	}
	if npc.IsDefeated && !isSelfResurrectionStarted {
		// Terminal death removes the attachment. An external resurrection
		// can show the status again if it returns during the active window.
		npc.stalkerResurrection.isEffectPublished = false
	}
	isCorruptorStageTwoStarted := !meta.isForcedDefeat && npc.IsDefeated &&
		npc.hasReviveLeft() && !npc.IsCorruptorStageTwo &&
		nounSpecies(npc.Plan.NounName) == "scaldronboss"
	if isCorruptorStageTwoStarted {
		npc.IsCorruptorStageTwo = true
	}
	isAreaShiftStarted := false
	if !npc.IsDefeated && isAreaAttack && hasZelemMeleePassive(npc.Plan) {
		isAreaShiftStarted = !now.Before(npc.status.areaShiftExpiresAt)
		npc.status.areaShiftExpiresAt = now.Add(4 * time.Second)
	}
	isSpawnStealthRevealed := npc.IsSpawnStealthActive &&
		isActionProfileFound && actionProfile.IsSpawnStealthed
	if isSpawnStealthRevealed {
		npc.IsSpawnStealthActive = false
	}
	if npc.IsDefeated {
		stopMutationLife(&npc, now)
		npc.nashiraSplit.isShaderActive = false
		npc.status.ragetuskEnrage = RagetuskEnrage{}
		npc.status.repairBlockedUntil = time.Time{}
		npc.status.oozeGrowthReadyTimestamp = 0
		if npc.status.oozeBaseMaximumHitPoint > 0 {
			npc.Plan.NPCProfile.HitPoint = npc.status.oozeBaseMaximumHitPoint
			npc.Plan.NPCProfile.GraphicsScale = npc.status.oozeBaseGraphicsScale
			npc.status.oozeBaseMaximumHitPoint = 0
			npc.status.oozeBaseGraphicsScale = 0
			npc.status.oozeGrowthDamageIncrease = 0
			npc.status.oozeGrowthStack = 0
			npc.Mutation.Growth = MutationGrowthState{}
		}
		npc.TargetObjectID = 0
		npc.TargetFaction = FactionUnknown
		npc.TargetOwner = ActionOwner{}
		npc.IsActionStarted = false
		npc.ActionOwner = ActionOwner{}
	}
	deletedOwnedObjectIDs := make([]uint32, 0, 1)
	if npc.IsDefeated && !isCorruptorStageTwoStarted {
		deletedOwnedObjectIDs = append(deletedOwnedObjectIDs, s.deactivateNashiraPassive(&npc)...)
		for _, objectID := range s.objectIDs {
			owned := s.npcs[objectID]
			if owned.Plan.OwnerObjectID != npc.Plan.ObjectID ||
				owned.IsDefeated || !owned.IsPublished ||
				!owned.Plan.IsEncounterAuxiliary || owned.Plan.IsOwnedDeathPersistent ||
				preservesCorruptorDeathChildren(npc, isCorruptorStageTwoStarted) {
				continue
			}
			owned.HitPoint = 0
			owned.IsDefeated = true
			stopMutationLife(&owned, now)
			deletedOwnedObjectIDs = append(deletedOwnedObjectIDs, s.deactivateNashiraPassive(&owned)...)
			owned.TargetObjectID = 0
			owned.TargetFaction = FactionUnknown
			owned.TargetOwner = ActionOwner{}
			owned.IsActionStarted = false
			owned.ActionOwner = ActionOwner{}
			s.npcs[objectID] = owned
			deletedOwnedObjectIDs = append(deletedOwnedObjectIDs, objectID)
		}
	}
	shieldDuration, isNomadWithDrone := NomadWithDroneShieldDurationForPlan(npc.Plan)
	isShieldStarted := !npc.IsDefeated && !npc.IsShieldTriggered && isNomadWithDrone &&
		npc.Plan.NPCProfile.HitPoint > 0 &&
		npc.HitPoint/npc.Plan.NPCProfile.HitPoint < 0.5
	if isShieldStarted {
		npc.IsShieldTriggered = true
		npc.IsShieldActive = true
		npc.invincitronShieldEnd = now.Add(shieldDuration)
		purgeInvincitronDebuffs(&npc)
	}
	isTurtleStarted := !npc.IsDefeated && !npc.IsTurtleTriggered &&
		isNomadSpecialThreeNoun(npc.Plan.NounName) &&
		npc.Plan.NPCProfile.HitPoint > 0 && npc.HitPoint > 0 &&
		npc.HitPoint/npc.Plan.NPCProfile.HitPoint <= 0.5
	if isTurtleStarted {
		npc.IsTurtleTriggered = true
		npc.IsTurtleActive = true
	}
	stored := npc
	if npc.IsDefeated {
		stored.forcedTravel = nil
	} else {
		stored.Plan.Position = landing
	}
	s.npcs[targetObjectID] = stored
	passiveHeals := s.applyNearbyLeechHeals(npc, appliedDamage, now)
	enragedObjectIDs := s.applyNearbyRagetuskEnrages(npc, now)
	remainingLocusActorCount := 0
	remainingMarkerSetCount := 0
	remainingActorCount := 0
	for _, objectID := range s.objectIDs {
		candidate := s.npcs[objectID]
		if (candidate.IsDefeated && !candidate.IsAffixResurrectionPending) || candidate.Plan.IsFixture {
			continue
		}
		remainingActorCount++
		if candidate.Plan.LocusID == npc.Plan.LocusID {
			remainingLocusActorCount++
		}
		if npc.Plan.MarkerSetName != "" &&
			candidate.Plan.MarkerSetName == npc.Plan.MarkerSetName {
			remainingMarkerSetCount++
		}
	}
	isTerminalDefeat := npc.IsDefeated && !isSelfResurrectionStarted &&
		!isCorruptorStageTwoStarted
	return DamageResult{
		Thorns:     thornsDamage(npc, sourceObjectID, appliedDamage, meta, s.affixDifficulty),
		IsPeriodic: isDamageOverTime, IsKnockback: isKnockback, HitDirection: hitDirection,
		AffixResurrectionFraction: affixResurrectionFraction,
		ObjectID:                  targetObjectID, DeletedOwnedObjectIDs: deletedOwnedObjectIDs,
		CorruptorTauntMask: corruptorTauntMask,
		LocusID:            npc.Plan.LocusID, MarkerSetName: npc.Plan.MarkerSetName,
		PreviousHealth: previousHealth, HitPoint: npc.HitPoint,
		Damage:                   appliedDamage + absorbedDamage,
		ResolvedDamage:           damage + absorbedDamage,
		IsAreaAttack:             isAreaAttack,
		AbsorbedDamage:           absorbedDamage,
		RemainingLocusActorCount: remainingLocusActorCount, RemainingActorCount: remainingActorCount,
		RemainingMarkerSetCount:    remainingMarkerSetCount,
		IsDefeated:                 isTerminalDefeat,
		IsAbsorptionShieldHit:      absorbedDamage > 0,
		IsAbsorptionShieldBroken:   absorbedDamage > 0 && npc.status.absorptionShieldAmount == 0,
		IsAbsorptionShieldRenewed:  isAbsorptionShieldRenewed,
		IsShieldStarted:            isShieldStarted,
		IsSpawnStealthRevealed:     isSpawnStealthRevealed,
		IsTurtleStarted:            isTurtleStarted,
		IsSelfResurrectionStarted:  isSelfResurrectionStarted,
		IsCorruptorStageTwoStarted: isCorruptorStageTwoStarted,
		IsAreaShiftStarted:         isAreaShiftStarted,
		IsLocusCleared:             !npc.Plan.IsFixture && isTerminalDefeat && remainingLocusActorCount == 0,
		AreAllNPCsDefeated:         !npc.Plan.IsFixture && isTerminalDefeat && remainingActorCount == 0,
		PassiveHeals:               passiveHeals,
		EnragedObjectIDs:           enragedObjectIDs,
	}, nil
}

func (s *Session) applyNearbyLeechHeals(
	damaged Snapshot, appliedDamage float32, now time.Time,
) []PassiveHeal {
	if appliedDamage <= 0 || damaged.Plan.IsFixture {
		return nil
	}
	heals := make([]PassiveHeal, 0, 1)
	for _, aura := range damaged.Plan.AffixAuras {
		if aura.ModifierName != "NocturnaSpecialLeech_HealModifier" {
			continue
		}
		candidate, isFound := s.npcs[aura.SourceObjectID]
		if !isFound || candidate.Plan.ObjectID == damaged.Plan.ObjectID ||
			candidate.IsDefeated || !candidate.IsPublished ||
			candidate.Faction != damaged.Faction ||
			NativePassiveAura(candidate.Plan) != "NocturnaSpecialLeech_HealAura" {
			continue
		}
		// Chunk 910 passes half the hit through HealDamage. The projected
		// NPC multiplier already includes party size and difficulty.
		multiplier := candidate.Plan.NPCProfile.DifficultyDamageMultiplier
		if multiplier <= 0 {
			multiplier = 1
		}
		amount := appliedDamage * 0.5 * multiplier
		isCritical := false
		if s.startupRandom != nil && s.criticalTuning.DamageBonus > 0 {
			// 0x9e5d8f samples even a fixed healing range before rolling critical.
			s.startupRandom.Float64()
			critical, err := sim.ResolveNonPlayerCriticalDamage(s.startupRandom, amount,
				sim.CriticalProfile{Rating: candidate.EffectiveCriticalRating()}, s.criticalTuning)
			if err != nil {
				log.Printf("Leech critical roll failed for NPC %d: %v", candidate.Plan.ObjectID, err)
			} else {
				amount, isCritical = critical.Damage, critical.IsCritical
			}
		}
		if now.Before(candidate.status.healingReductionEnd) {
			amount *= 1 - candidate.status.healingReduction
		}
		amount = min(candidate.Plan.NPCProfile.HitPoint-candidate.HitPoint, amount)
		if amount <= 0 {
			continue
		}
		candidate.HitPoint += amount
		s.npcs[aura.SourceObjectID] = candidate
		heals = append(heals, PassiveHeal{
			SourceObjectID: damaged.Plan.ObjectID,
			Target:         candidate,
			IsCritical:     isCritical,
			Amount:         amount,
		})
	}
	return heals
}

func isNomadSpecialThreeNoun(nounName string) bool {
	species := nounSpecies(nounName)
	return species == "nomadspecialthree"
}

func isShieldDamageImmune(npc Snapshot, sourcePosition *game.Vec3, isFieldDamage, isPeriodic bool) bool {
	_, isDirectional := NomadShielderDirectionalShieldProfile(npc.Plan)
	if !isDirectional {
		return true
	}
	// A field/drain tick has no incoming frontal strike. Keep scripted full
	// immunity shields separate from this directional interception rule.
	if isFieldDamage || isPeriodic {
		return false
	}
	if sourcePosition == nil {
		return true
	}
	incoming := sourcePosition.Sub(npc.Plan.Position)
	incomingLength := incoming.Length()
	facingLength := npc.Facing.Length()
	if incomingLength <= 0 || facingLength <= 0 {
		return false
	}
	incoming = incoming.Scale(1 / incomingLength)
	facing := npc.Facing.Scale(1 / facingLength)
	if incoming.Z >= 0.4 {
		return false
	}
	return incoming.X*facing.X+incoming.Y*facing.Y+incoming.Z*facing.Z > 0
}

func (s *Session) Heal(objectID uint32, amount float32) (Snapshot, float32, error) {
	if s == nil || objectID == 0 || math.IsNaN(float64(amount)) ||
		math.IsInf(float64(amount), 0) || amount <= 0 {
		return Snapshot{}, 0, errors.New("invalid npc healing")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshAttributeMirrorsLocked()
	npc, isFound := s.npcs[objectID]
	if !isFound || !npc.IsPublished || npc.IsDefeated || npc.HitPoint <= 0 {
		return Snapshot{}, 0, fmt.Errorf("npcHealingUnavailable: %d", objectID)
	}
	maximumHitPoint := npc.Plan.NPCProfile.HitPoint
	if maximumHitPoint <= 0 {
		return Snapshot{}, 0, fmt.Errorf("npcHealingMaximum: %d", objectID)
	}
	previousHitPoint := npc.HitPoint
	if time.Now().Before(npc.status.healingReductionEnd) {
		amount *= 1 - npc.status.healingReduction
	}
	npc.HitPoint = min(maximumHitPoint, previousHitPoint+amount)
	healedAmount := npc.HitPoint - previousHitPoint
	s.npcs[objectID] = npc
	return npc, healedAmount, nil
}

func (s *Session) IncreaseMana(
	objectID uint32, amount float32,
) (Snapshot, error) {
	if s == nil || objectID == 0 || amount <= 0 ||
		math.IsNaN(float64(amount)) || math.IsInf(float64(amount), 0) {
		return Snapshot{}, errors.New("invalid npc mana increase")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || !npc.IsPublished || npc.IsDefeated || npc.HitPoint <= 0 {
		return Snapshot{}, fmt.Errorf("npcManaUnavailable: %d", objectID)
	}
	npc.ManaPoint += amount
	s.npcs[objectID] = npc
	return npc, nil
}

// Resurrect retains both per-instance reward gates (including Repair and boss transitions).
func (e *Session) Resurrect(objectID uint32, hitPointFraction float32) (Snapshot, error) {
	npc, err := e.resurrect(objectID, hitPointFraction, false, 0)
	if err != nil {
		return Snapshot{}, fmt.Errorf("resurrectApply: %w", err)
	}
	return npc, nil
}

// ResurrectWithoutLoot implements the five indexed resurrection Lua callers'
// MarkCantDropLoot without inferring MarkNotWorthXP.
func (e *Session) ResurrectWithoutLoot(objectID uint32, hitPointFraction float32) (Snapshot, error) {
	npc, err := e.resurrect(objectID, hitPointFraction, true, 0)
	if err != nil {
		return Snapshot{}, fmt.Errorf("resurrectLootApply: %w", err)
	}
	return npc, nil
}

const AffixResurrectionDuration = 2030 * time.Millisecond

func (e *Session) ResurrectFromAffix(objectID uint32, hitPointFraction float32) (Snapshot, error) {
	npc, err := e.resurrect(objectID, hitPointFraction, true, AffixResurrectionDuration)
	if err != nil {
		return Snapshot{}, fmt.Errorf("affixResurrect: %w", err)
	}
	return npc, nil
}

func (e Snapshot) hasReviveLeft() bool {
	return e.ReviveCount < 2
}

func (e Snapshot) CanRevive() bool {
	return e.IsPublished && e.IsDefeated && !e.Plan.IsFixture && e.hasReviveLeft() && !IsResurrectionBlocked(e.Plan)
}

func (s *Session) resurrect(
	objectID uint32, hitPointFraction float32, isLootSuppressed bool, damageImmunityDuration time.Duration,
) (Snapshot, error) {
	if s == nil || objectID == 0 || hitPointFraction <= 0 ||
		hitPointFraction > 1 || math.IsNaN(float64(hitPointFraction)) ||
		math.IsInf(float64(hitPointFraction), 0) {
		return Snapshot{}, errors.New("invalid npc resurrection")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || !npc.CanRevive() {
		return Snapshot{}, fmt.Errorf("npcResurrectionUnavailable: %d", objectID)
	}
	maximumHitPoint := npc.Plan.NPCProfile.HitPoint
	if maximumHitPoint <= 0 {
		return Snapshot{}, fmt.Errorf("npcResurrectionMaximum: %d", objectID)
	}
	npc.HitPoint = maximumHitPoint * hitPointFraction
	npc.ManaPoint = npc.Plan.NPCProfile.PowerPoint
	npc.ReviveCount++
	npc.IsDefeated = false
	npc.IsBlastopodDeployed = false
	isAffixResurrection := npc.IsAffixResurrectionPending
	npc.IsAffixResurrectionPending = false
	npc.repairStackCount = 0
	npc.TargetObjectID = 0
	npc.TargetFaction = FactionUnknown
	npc.TargetOwner = ActionOwner{}
	npc.IsActionStarted = false
	npc.ActionOwner = ActionOwner{}
	npc.ActionGeneration++
	if npc.ActionGeneration == 0 {
		npc.ActionGeneration = 1
	}
	// Build 103 modifiers 407 and 896 persist until the object is destroyed.
	previous := npc.status
	npc.status = status{
		persistentResurrectReadyAt: previous.persistentResurrectReadyAt,
		carapaceDamageMaximum:      previous.carapaceDamageMaximum,
	}
	if npc.Plan.HasAffixModifier(ShieldedModifierName) && !previous.isDynosphereShield {
		npc.status.absorptionShieldAmount = previous.absorptionShieldAmount
		npc.status.absorptionShieldMaximum = previous.absorptionShieldMaximum
		npc.status.absorptionShieldReadyAt = previous.absorptionShieldReadyAt
		npc.status.absorptionShieldRecharge = previous.absorptionShieldRecharge
	}
	now := time.Now()
	npc.stalkerResurrection.revive(now)
	if isLootSuppressed && HasStalkerResurrection(npc.Plan) {
		// Idle AI can reacquire the hunter before gen_death_resurrected finishes.
		npc.actionRetryAt = now.Add(StalkerResurrectionDuration)
	}
	if isAffixResurrection {
		npc.status.affixResurrectionEffectEnd = now.Add(AffixResurrectionDuration)
	}
	if damageImmunityDuration > 0 {
		npc.status.damageImmunityEnd = now.Add(damageImmunityDuration)
	}
	npc.Plan.SupportIdleMovementBuff = 0
	npc.combatIdle = combatIdleState{}
	npc.targetTooFar = targetTooFarState{}
	mutationGeneration := npc.Mutation.Generation + 1
	if mutationGeneration == 0 {
		mutationGeneration = 1
	}
	pendingEliteHeal := npc.Mutation.Transform
	retirement := npc.Mutation.Retirement
	if npc.Mutation.IsDeactivatePending {
		retirement = MutationRetirementState{Generation: npc.Mutation.Generation,
			BeamTargetObjectID:   npc.Mutation.Beam.TargetObjectID,
			BeamTargetGeneration: npc.Mutation.Beam.TargetGeneration,
			IsBeamPending:        npc.Mutation.Beam.IsActive, IsDeactivatePending: true}
	}
	npc.Mutation = MutationState{Generation: mutationGeneration,
		Events: npc.Mutation.Events, EventCount: npc.Mutation.EventCount,
		NextSequence: npc.Mutation.NextSequence, Retirement: retirement}
	if pendingEliteHeal.IsFullHealPending && npc.Plan.IsEliteModifierApplied() {
		// EliteModifier survives death. Its already accepted post-yield heal
		// resumes on this restored object, while the old beam/transform ends.
		npc.Mutation.Transform = MutationTransformState{
			SourceObjectID:    pendingEliteHeal.SourceObjectID,
			SourceGeneration:  pendingEliteHeal.SourceGeneration,
			IsFullHealPending: true, HealAfter: pendingEliteHeal.HealAfter,
		}
	}
	cinematicGeneration := npc.cinematic.generation + 1
	if cinematicGeneration == 0 {
		cinematicGeneration = 1
	}
	npc.cinematic = cinematicHold{generation: cinematicGeneration}
	npc.zapCharge = nil
	npc.voltroidCharge = voltroidChargeCounter{}
	npc.BarracudaShotReadyAt = time.Time{}
	npc.BarracudaBlinkReadyAt = time.Time{}
	if npc.IsCorruptorStageTwo {
		npc.Plan.ActionProfile = corruptorPoseProfile(0.5)
		npc.Plan.IsActionKnown = true
		npc.corruptorCombat = corruptorCombat{specialProfile: npc.Plan.ActionProfile.Clone()}
	}
	npc.Plan.IsLootSuppressed = npc.Plan.IsLootSuppressed || isLootSuppressed
	markScenarioResurrection(&npc)
	s.npcs[objectID] = npc
	return npc, nil
}

// SetCorruptorPhase changes the next special without retiring an ongoing cast.
func (s *Session) SetCorruptorPhase(
	objectID uint32, profile ActionProfile, isPhaseChange bool,
) (Snapshot, error) {
	if s == nil || objectID == 0 || profile.Family == ActionUnknown ||
		profile.AbilityName == "" {
		return Snapshot{}, errors.New("invalid npc action profile")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || !npc.IsPublished || npc.IsDefeated || npc.Plan.IsFixture {
		return Snapshot{}, fmt.Errorf("npcActionProfileUnavailable: %d", objectID)
	}
	if !IsCorruptorNoun(npc.Plan.NounName) {
		return Snapshot{}, fmt.Errorf("corruptorUnavailable: %d", objectID)
	}
	npc.corruptorCombat.specialProfile = profile.Clone()
	if isPhaseChange && npc.IsActionStarted {
		s.npcs[objectID] = npc
		return npc, nil
	}
	npc.Plan.ActionProfile = profile.Clone()
	npc.Plan.IsActionKnown = true
	npc.IsActionStarted = false
	npc.ActionOwner = ActionOwner{}
	npc.ActionGeneration++
	s.npcs[objectID] = npc
	return npc, nil
}

// EnterCorruptorStageTwo keeps the encounter identity while adopting the new form from build 103 chunk 991.
func (s *Session) EnterCorruptorStageTwo(objectID uint32, nounName string, profile game.CampaignNPCProfile) (Snapshot, error) {
	if s == nil || objectID == 0 || !IsCorruptorStageTwoNoun(nounName) {
		return Snapshot{}, errors.New("invalid npc noun replacement")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || !npc.IsPublished || npc.IsDefeated || npc.Plan.IsFixture || !npc.IsCorruptorStageTwo {
		return Snapshot{}, fmt.Errorf("npcNounReplacementUnavailable: %d", objectID)
	}
	npc.Plan.NounName = nounName
	if profile.IsKnown && profile.HitPoint > 0 {
		npc.Plan.NPCProfile = profile
		npc.HitPoint = profile.HitPoint
	}
	s.npcs[objectID] = npc
	return npc, nil
}

func (s *Session) DefeatedCandidates(
	source game.Vec3, maximumRange float32,
) []Snapshot {
	if s == nil || !zonegeometry.IsFinite(source) || maximumRange <= 0 ||
		math.IsNaN(float64(maximumRange)) || math.IsInf(float64(maximumRange), 0) {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	candidate := make([]Snapshot, 0)
	for _, objectID := range s.objectIDs {
		npc := s.npcs[objectID]
		if !npc.CanRevive() ||
			!zonegeometry.ContainsSphereStrict(source, npc.Plan.Position, maximumRange+npc.Plan.SpatialRadius()) {
			continue
		}
		candidate = append(candidate, npc)
	}
	slices.SortFunc(candidate, func(left Snapshot, right Snapshot) int {
		leftDistance := zonegeometry.Distance(source, left.Plan.Position)
		rightDistance := zonegeometry.Distance(source, right.Plan.Position)
		if leftDistance < rightDistance {
			return -1
		}
		if leftDistance > rightDistance {
			return 1
		}
		return cmp.Compare(left.Plan.ObjectID, right.Plan.ObjectID)
	})
	return candidate
}

func (s *Session) FirstLowHealthAlly(
	source Snapshot, maximumRange float32, healthFraction float32, at time.Time,
) (Snapshot, bool) {
	if s == nil || !zonegeometry.IsFinite(source.Plan.Position) || maximumRange <= 0 ||
		healthFraction <= 0 || healthFraction >= 1 ||
		math.IsNaN(float64(maximumRange)) || math.IsInf(float64(maximumRange), 0) {
		return Snapshot{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, objectID := range s.objectIDs {
		npc := s.npcs[objectID]
		maximumHitPoint := npc.Plan.NPCProfile.HitPoint
		if npc.IsDefeated || !npc.IsPublished || npc.IsBirthPending || npc.Plan.IsFixture ||
			npc.Faction != source.Faction || npc.IsIntangibleAt(at) ||
			npc.HitPoint <= 0 || maximumHitPoint <= 0 ||
			npc.HitPoint/maximumHitPoint >= healthFraction ||
			!zonegeometry.ContainsSphereStrict(source.Plan.Position, npc.Plan.Position, maximumRange+npc.Plan.SpatialRadius()) {
			continue
		}
		return npc, true
	}
	return Snapshot{}, false
}

func (s *Session) HasSameSpeciesAlly(
	sourceObjectID uint32, maximumRange float32,
) bool {
	if s == nil || sourceObjectID == 0 || maximumRange <= 0 ||
		math.IsNaN(float64(maximumRange)) ||
		math.IsInf(float64(maximumRange), 0) {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	source, isFound := s.npcs[sourceObjectID]
	if !isFound || source.IsDefeated || !source.IsPublished {
		return false
	}
	sourceSpecies := nounSpecies(source.Plan.NounName)
	for _, objectID := range s.objectIDs {
		candidate := s.npcs[objectID]
		if objectID == sourceObjectID || candidate.IsDefeated ||
			!candidate.IsPublished || candidate.Faction != source.Faction ||
			nounSpecies(candidate.Plan.NounName) != sourceSpecies ||
			!zonegeometry.ContainsSphereStrict(source.Plan.Position, candidate.Plan.Position, maximumRange+candidate.Plan.SpatialRadius()) {
			continue
		}
		return true
	}
	return false
}

func (s *Session) HasLivingAlly(sourceObjectID uint32, maximumRange float32) bool {
	if s == nil || sourceObjectID == 0 || maximumRange <= 0 ||
		math.IsNaN(float64(maximumRange)) || math.IsInf(float64(maximumRange), 0) {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	source, isFound := s.npcs[sourceObjectID]
	if !isFound || source.IsDefeated || !source.IsPublished {
		return false
	}
	for _, objectID := range s.objectIDs {
		candidate := s.npcs[objectID]
		if objectID == sourceObjectID || candidate.Faction != source.Faction ||
			candidate.IsDefeated || !candidate.IsPublished || candidate.Plan.IsFixture ||
			candidate.HitPoint <= 0 || !zonegeometry.ContainsSphereStrict(source.Plan.Position, candidate.Plan.Position, maximumRange+candidate.Plan.SpatialRadius()) {
			continue
		}
		return true
	}
	return false
}

func (s *Session) FirstLivingAlly(
	sourceObjectID uint32, maximumRange float32,
) (Snapshot, bool) {
	return s.firstLivingAlly(sourceObjectID, maximumRange, time.Time{})
}

func (s *Session) FirstUnhastedAlly(sourceObjectID uint32, maximumRange float32, at time.Time) (Snapshot, bool) {
	return s.firstLivingAlly(sourceObjectID, maximumRange, at)
}

func (s *Session) firstLivingAlly(sourceObjectID uint32, maximumRange float32, at time.Time) (Snapshot, bool) {
	if s == nil || sourceObjectID == 0 || maximumRange <= 0 ||
		math.IsNaN(float64(maximumRange)) || math.IsInf(float64(maximumRange), 0) {
		return Snapshot{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	source, isFound := s.npcs[sourceObjectID]
	if !isFound || source.IsDefeated || !source.IsPublished {
		return Snapshot{}, false
	}
	allies := make([]Snapshot, 0)
	for _, objectID := range s.objectIDs {
		candidate := s.npcs[objectID]
		if objectID == sourceObjectID || candidate.Faction != source.Faction ||
			candidate.IsDefeated || !candidate.IsPublished || candidate.Plan.IsFixture ||
			!at.IsZero() && candidate.IsZelemHasted(at) ||
			candidate.HitPoint <= 0 || !zonegeometry.ContainsSphereStrict(source.Plan.Position, candidate.Plan.Position, maximumRange+candidate.Plan.SpatialRadius()) {
			continue
		}
		allies = append(allies, candidate)
	}
	slices.SortFunc(allies, func(left Snapshot, right Snapshot) int {
		leftDistance := zonegeometry.Distance(source.Plan.Position, left.Plan.Position)
		rightDistance := zonegeometry.Distance(source.Plan.Position, right.Plan.Position)
		if leftDistance < rightDistance {
			return -1
		}
		if leftDistance > rightDistance {
			return 1
		}
		return cmp.Compare(left.Plan.ObjectID, right.Plan.ObjectID)
	})
	if len(allies) == 0 {
		return Snapshot{}, false
	}
	return allies[0], true
}

func (s *Session) FocusAllies(
	sourceObjectID uint32, targetObjectID uint32, maximumRange float32,
) error {
	if s == nil || sourceObjectID == 0 || targetObjectID == 0 || maximumRange <= 0 ||
		math.IsNaN(float64(maximumRange)) || math.IsInf(float64(maximumRange), 0) {
		return errors.New("invalid npc ally focus")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	source, isFound := s.npcs[sourceObjectID]
	if !isFound || source.IsDefeated || !source.IsPublished {
		return fmt.Errorf("npcFocusSource: %d", sourceObjectID)
	}
	for _, objectID := range s.objectIDs {
		ally := s.npcs[objectID]
		if ally.Faction != source.Faction || ally.IsDefeated || !ally.IsPublished ||
			ally.Plan.IsFixture || zonegeometry.Distance(
			source.Plan.Position, ally.Plan.Position,
		) > maximumRange {
			continue
		}
		ally.TargetObjectID = targetObjectID
		ally.TargetFaction = FactionPlayerAligned
		ally.TargetOwner = source.TargetOwner
		s.npcs[objectID] = ally
	}
	return nil
}

func (e Snapshot) ThornDartReadyAt() time.Time {
	return e.status.thornDartReadyAt
}

func (e *Session) PayThornDartCooldown(plan AttackPlan, startedAt time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	actor, isFound := e.npcs[plan.SourceObjectID]
	if !isFound || actor.IsDefeated || !actor.IsActionStarted || actor.ActionGeneration != plan.ActionGeneration ||
		plan.Profile.AbilityName != "ThornDart" || startedAt.Before(actor.ThornDartReadyAt()) {
		return false
	}
	actor.status.thornDartReadyAt = startedAt.Add(plan.Profile.Cooldown)
	e.npcs[plan.SourceObjectID] = actor
	return true
}

func (s *Session) OtherSpeciesAlliesInSphere(
	sourceObjectID uint32, center game.Vec3, radius float32,
) []Snapshot {
	if s == nil || sourceObjectID == 0 || !zonegeometry.IsFinite(center) || radius <= 0 ||
		math.IsNaN(float64(radius)) || math.IsInf(float64(radius), 0) {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	source, isFound := s.npcs[sourceObjectID]
	if !isFound || source.IsDefeated || !source.IsPublished {
		return nil
	}
	sourceSpecies := nounSpecies(source.Plan.NounName)
	var allies []Snapshot
	for _, objectID := range s.objectIDs {
		candidate := s.npcs[objectID]
		if objectID == sourceObjectID || candidate.Faction != source.Faction ||
			candidate.IsDefeated || !candidate.IsPublished || candidate.IsBirthPending || candidate.Plan.IsFixture ||
			candidate.HitPoint <= 0 || candidate.Plan.NPCProfile.HitPoint <= 0 ||
			nounSpecies(candidate.Plan.NounName) == sourceSpecies ||
			!zonegeometry.ContainsSphereStrict(candidate.Plan.Position, center, radius+candidate.Plan.SpatialRadius()) {
			continue
		}
		allies = append(allies, candidate)
	}
	return allies
}

func nounSpecies(nounName string) string {
	species := strings.TrimSuffix(strings.ToLower(nounName), ".noun")
	for _, suffix := range []string{"_3", "_2", "_captain"} {
		species = strings.TrimSuffix(species, suffix)
	}
	return species
}

func (s *Session) EndShield(objectID uint32) error {
	if s == nil || objectID == 0 {
		return errors.New("invalid npc shield")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated || !npc.IsShieldTriggered {
		return fmt.Errorf("npcShieldMissing: %d", objectID)
	}
	npc.IsShieldActive = false
	s.npcs[objectID] = npc
	return nil
}

func (s *Session) EndTurtle(objectID uint32) error {
	if s == nil || objectID == 0 {
		return errors.New("invalid npc turtle")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || !npc.IsTurtleTriggered {
		return fmt.Errorf("npcTurtleMissing: %d", objectID)
	}
	npc.IsTurtleActive = false
	s.npcs[objectID] = npc
	return nil
}

func (s *Session) StartShield(objectID uint32) error {
	if s == nil || objectID == 0 {
		return errors.New("invalid npc shield")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcShieldMissing: %d", objectID)
	}
	npc.IsShieldTriggered = true
	npc.IsShieldActive = true
	s.npcs[objectID] = npc
	return nil
}

func (s *Session) FacePosition(objectID uint32, position game.Vec3) error {
	if s == nil || objectID == 0 || !zonegeometry.IsFinite(position) {
		return errors.New("invalid npc facing")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcFacingMissing: %d", objectID)
	}
	facing := directionTo(npc.Plan.Position, position)
	if facing.Length() <= 0 {
		return errors.New("npc facing direction unavailable")
	}
	npc.Facing = facing
	s.npcs[objectID] = npc
	return nil
}

func (s *Session) LiveSnapshots() []Snapshot {
	return s.liveSnapshots(false)
}

func (s *Session) liveSnapshots(isPendingBirthIncluded bool) []Snapshot {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshAttributeMirrorsLocked()
	snapshots := make([]Snapshot, 0, len(s.objectIDs))
	now := time.Now()
	for _, objectID := range s.objectIDs {
		if s.npcs[objectID].IsDefeated || (s.npcs[objectID].IsBirthPending && !isPendingBirthIncluded) {
			continue
		}
		snapshots = append(snapshots, s.npcs[objectID].sampleJump(now))
	}
	return snapshots
}

// LiveSnapshotsNear is LiveSnapshots limited to actors whose XY position lies
// within radius of center. The order matches LiveSnapshots.
func (s *Session) LiveSnapshotsNear(center game.Vec3, radius float32) []Snapshot {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshAttributeMirrorsLocked()
	var snapshots []Snapshot
	now := time.Now()
	for _, objectID := range s.objectIDs {
		// Index the fields in place: a Snapshot is over 13 KB and most are skipped.
		if s.npcs[objectID].IsDefeated || s.npcs[objectID].IsBirthPending {
			continue
		}
		position := s.npcs[objectID].Plan.Position
		jump := s.npcs[objectID].forcedTravel
		if jump != nil && position == jump.Destination {
			position = jump.PositionAt(now)
		}
		deltaX, deltaY := position.X-center.X, position.Y-center.Y
		if deltaX*deltaX+deltaY*deltaY > radius*radius {
			continue
		}
		snapshots = append(snapshots, s.npcs[objectID].sampleJump(now))
	}
	return snapshots
}

func (s *Session) LivingActorCount() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	count := 0
	for _, objectID := range s.objectIDs {
		npc := s.npcs[objectID]
		if npc.IsDefeated || npc.Plan.IsFixture {
			continue
		}
		count++
	}
	return count
}

func (s *Session) LivingMarkerSetActorCount(markerSetName string) int {
	if s == nil || markerSetName == "" {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	count := 0
	for _, objectID := range s.objectIDs {
		npc := s.npcs[objectID]
		if npc.IsDefeated || npc.HitPoint <= 0 ||
			npc.Plan.MarkerSetName != markerSetName {
			continue
		}
		count++
	}
	return count
}

func (s *Session) LiveActorObjectIDs() []uint32 {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	objectIDs := make([]uint32, 0, len(s.objectIDs))
	for _, objectID := range s.objectIDs {
		npc := s.npcs[objectID]
		if npc.IsDefeated || !npc.IsPublished || npc.Plan.IsFixture ||
			npc.HitPoint <= 0 {
			continue
		}
		objectIDs = append(objectIDs, objectID)
	}
	slices.Sort(objectIDs)
	return objectIDs
}

func (s *Session) Snapshots() []Snapshot {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshAttributeMirrorsLocked()
	snapshots := make([]Snapshot, 0, len(s.objectIDs))
	now := time.Now()
	for _, objectID := range s.objectIDs {
		snapshots = append(snapshots, s.npcs[objectID].sampleJump(now))
	}
	return snapshots
}

func (s *Session) NPC(objectID uint32) (Snapshot, bool) {
	if s == nil || objectID == 0 {
		return Snapshot{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshAttributeMirrorsLocked()
	npc, isFound := s.npcs[objectID]
	return npc.sampleJump(time.Now()), isFound
}

func (s *Session) LiveNPC(objectID uint32) (Snapshot, bool) {
	npc, isFound := s.NPC(objectID)
	if !isFound || npc.IsDefeated || !npc.IsPublished || npc.IsBirthPending || npc.HitPoint <= 0 {
		return Snapshot{}, false
	}
	return npc, true
}

func (e *Session) Faction(objectID uint32) Faction {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.npcs[objectID].Faction
}

func (s *Session) SetPosition(objectID uint32, position game.Vec3) error {
	if s == nil || objectID == 0 || !zonegeometry.IsFinite(position) {
		return errors.New("npc position invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcPositionMissing: %d", objectID)
	}
	// Teleports and forced corrections preserve heading.
	npc.forcedTravel = nil
	npc.Plan.Position = position
	npc.PositionRevision++
	s.npcs[objectID] = npc
	return nil
}

func directionTo(source game.Vec3, target game.Vec3) game.Vec3 {
	direction := target.Sub(source)
	length := direction.Length()
	if length <= 0 {
		return game.Vec3{}
	}
	return direction.Scale(1 / length)
}
