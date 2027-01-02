package boss

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/darkspinnet/darkspin/server/game"
	zonecallback "github.com/darkspinnet/darkspin/server/zone/callback"
	zonegeometry "github.com/darkspinnet/darkspin/server/zone/geometry"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

const genericTriggerCallback = "DirectorTrigger_SpawnBoss"

type Phase uint8

const (
	PhaseDormant Phase = iota
	PhaseArming
	PhaseActive
	PhaseComplete
)

type Transition struct {
	LeaderObjectID     uint32
	NextWaveActorCount int
	NextWaveOrdinal    int
	IsLeaderDefeated   bool
	IsComplete         bool
}

type Snapshot struct {
	Phase                 Phase
	IsInitialChain        bool
	IsLeaderDeferred      bool
	Publication           game.CampaignDirectorPublication
	LeaderObjectID        uint32
	DisplayedBossObjectID uint32
	IsDisplayedBossSet    bool
	LeaderHitPoint        float32
	Plans                 []zonenpc.SpawnPlan
	LiveObjectIDs         []uint32
	FirstWaveAddObjectIDs []uint32
	PreWaveTarget         int
	PreWaveCount          int
	IsFinalWaveAdmitted   bool
	IsSecondWaveRequested bool
	IsSecondWaveAdmitted  bool
	IsBeamOutReserved     bool
	IsBeamOutCommitted    bool
}

type Session struct {
	spawnRules            game.BossSpawnRules
	mu                    sync.RWMutex
	phase                 Phase
	isInitialChain        bool
	isLeaderDeferred      bool
	publication           game.CampaignDirectorPublication
	leaderObjectID        uint32
	displayedBossObjectID uint32
	isDisplayedBossSet    bool
	leaderHitPoint        float32
	plans                 []zonenpc.SpawnPlan
	liveObjectIDs         map[uint32]bool
	firstWaveAddObjectIDs map[uint32]bool
	preWaveTarget         int
	preWaveCount          int
	isFinalWaveAdmitted   bool
	isFollowupRequested   bool
	isLeaderAdmitted      bool
	isBeamOutReserved     bool
	isBeamOutCommitted    bool
}

func NewSession(rules ...game.BossSpawnRules) *Session {
	spawnRules := game.DefaultBossSpawnRules()
	if len(rules) != 0 {
		spawnRules = rules[0].Resolved()
	}
	return &Session{spawnRules: spawnRules}
}

func (s *Session) Arm(
	publication game.CampaignDirectorPublication, plans []zonenpc.SpawnPlan,
) error {
	err := s.ArmWaves(publication, plans, 3)
	if err != nil {
		return fmt.Errorf("bossArm: %w", err)
	}
	return nil
}

// ArmWaves freezes the party draw before the first spawn.
func (s *Session) ArmWaves(
	publication game.CampaignDirectorPublication, plans []zonenpc.SpawnPlan, target int,
) error {
	if target < 3 || target > 5 {
		return errors.New("boss wave target invalid")
	}
	if s == nil {
		return errors.New("boss arm: nil session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.canArm(publication, plans)
	if err != nil {
		return fmt.Errorf("armCheck: %w", err)
	}
	s.phase = PhaseArming
	s.isInitialChain = isInitialPublication(publication)
	s.isLeaderDeferred = len(plans) > 1
	s.preWaveTarget = target
	s.publication = clonePublication(publication)
	s.leaderObjectID = plans[0].ObjectID
	s.displayedBossObjectID = 0
	s.isDisplayedBossSet = false
	s.leaderHitPoint = plans[0].NPCProfile.HitPoint
	s.plans = make([]zonenpc.SpawnPlan, len(plans))
	for index, plan := range plans {
		s.plans[index] = plan.Clone()
	}
	return nil
}

func (s *Session) CanArm(
	publication game.CampaignDirectorPublication, plans []zonenpc.SpawnPlan,
) error {
	if s == nil {
		return errors.New("boss arm: nil session")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.canArm(publication, plans)
}

func (s *Session) canArm(
	publication game.CampaignDirectorPublication, plans []zonenpc.SpawnPlan,
) error {
	if s.phase != PhaseDormant || len(plans) == 0 ||
		publication.MarkerSetName == "" || publication.TriggerMarkerID == 0 {
		return errors.New("boss arm: invalid")
	}
	if !plans[0].IsBoss || plans[0].ObjectID == 0 {
		return errors.New("boss arm: missing leader")
	}
	if IsFinalBossNoun(plans[0].NounName) && plans[0].IsCaptain {
		return errors.New("boss arm: destructor cannot be a captain")
	}
	isInitialChain := isInitialPublication(publication)
	isGeneric := isGenericCallback(publication.CallbackName) &&
		publication.EventName != ""
	if !isInitialChain && !isGeneric {
		return errors.New("boss arm: unsupported publication")
	}
	if isInitialChain {
		expectedCount := 1
		if len(plans) > 1 {
			expectedCount += 4 * int(s.spawnRules.Resolved().OpeningAddsPerAnchor)
		}
		if len(plans) != expectedCount ||
			!zonenpc.IsBossIdentityValid(plans[0].BossIdentity) {
			return errors.New("boss arm: invalid Illust identity")
		}
	} else if plans[0].BossIdentity.IsKnown {
		if !zonenpc.IsBossIdentityValid(plans[0].BossIdentity) {
			return errors.New("boss arm: invalid generic identity")
		}
	}
	for index, plan := range plans {
		if !strings.EqualFold(plan.MarkerSetName, publication.MarkerSetName) ||
			plan.ObjectID != plans[0].ObjectID+uint32(index) {
			return fmt.Errorf("boss arm plan[%d]: invalid", index)
		}
	}
	return nil
}

func (s *Session) Admit(plans []zonenpc.SpawnPlan) error {
	err := s.AdmitPlans(plans, plans)
	if err != nil {
		return fmt.Errorf("bossPlans: %w", err)
	}
	return nil
}

// AdmitPlans checks the armed request before accepting the canonical plans
// returned by NPC admission. Normalized poses must not replace armed identity.
func (s *Session) AdmitPlans(plans, admittedPlans []zonenpc.SpawnPlan) error {
	if s == nil {
		return errors.New("boss admit: nil session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.canAdmit(plans)
	if err != nil {
		return fmt.Errorf("armedCheck: %w", err)
	}
	err = validateCanonicalPlans(plans, admittedPlans)
	if err != nil {
		return fmt.Errorf("admittedCheck: %w", err)
	}
	s.plans = make([]zonenpc.SpawnPlan, len(admittedPlans))
	for index, plan := range admittedPlans {
		s.plans[index] = plan.Clone()
	}
	s.phase = PhaseActive
	firstLiveIndex := 0
	if s.isLeaderDeferred {
		firstLiveIndex = 1
		s.preWaveCount = 1
	}
	s.liveObjectIDs = make(map[uint32]bool, len(plans)-firstLiveIndex)
	s.firstWaveAddObjectIDs = make(map[uint32]bool, len(plans)-1)
	for index, plan := range admittedPlans {
		if index < firstLiveIndex {
			continue
		}
		s.liveObjectIDs[plan.ObjectID] = true
		if index != 0 {
			s.firstWaveAddObjectIDs[plan.ObjectID] = true
		}
	}
	return nil
}

func (s *Session) CanAdmit(plans []zonenpc.SpawnPlan) error {
	if s == nil {
		return errors.New("boss admit: nil session")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.canAdmit(plans)
}

func (s *Session) canAdmit(plans []zonenpc.SpawnPlan) error {
	if s.phase != PhaseArming || len(plans) != len(s.plans) {
		return errors.New("boss admit: invalid")
	}
	for index, plan := range plans {
		if !plan.IsEqual(s.plans[index]) {
			return fmt.Errorf("boss admit plan[%d]: changed", index)
		}
	}
	return nil
}

func (s *Session) ObserveDamage(
	result zonenpc.DamageResult,
) (Transition, error) {
	if s == nil {
		return Transition{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Developer victory can complete the encounter while its NPCs remain alive.
	// Their subsequent combat belongs to the NPC session and cannot advance an
	// already completed boss encounter.
	if s.phase == PhaseComplete {
		return Transition{}, nil
	}
	if result.ObjectID == 0 || result.MarkerSetName == "" ||
		!strings.EqualFold(result.MarkerSetName, s.publication.MarkerSetName) {
		return Transition{}, nil
	}
	// Scripted summons can inherit the boss marker without joining its wave.
	// Their damage/death belongs to the NPC session, not this encounter roster.
	isEncounterActor := false
	for _, plan := range s.plans {
		if plan.ObjectID == result.ObjectID {
			isEncounterActor = true
			break
		}
	}
	if !isEncounterActor {
		return Transition{}, nil
	}
	// A revived opening add can remain alive while captain entry is pending.
	// Only admitted live actors may report damage in either combat phase.
	if (s.phase != PhaseActive && s.phase != PhaseArming) || !s.liveObjectIDs[result.ObjectID] {
		return Transition{}, errors.New("boss damage: unexpected actor")
	}
	if result.ObjectID == s.leaderObjectID {
		if result.HitPoint < 0 || result.HitPoint > result.PreviousHealth {
			return Transition{}, errors.New("boss damage: invalid leader health")
		}
		s.leaderHitPoint = result.HitPoint
	}
	if result.IsDefeated {
		delete(s.liveObjectIDs, result.ObjectID)
	}
	transition := Transition{
		LeaderObjectID:   s.leaderObjectID,
		IsLeaderDefeated: result.IsDefeated && result.ObjectID == s.leaderObjectID,
	}
	if s.isLeaderDeferred && !s.isLeaderAdmitted && s.phase == PhaseActive &&
		len(s.liveObjectIDs) == 0 {
		s.isFollowupRequested = true
		s.phase = PhaseArming
		transition.NextWaveActorCount = 1
		transition.NextWaveOrdinal = s.preWaveCount + 1
		if s.preWaveCount < s.preWaveTarget {
			transition.NextWaveActorCount = len(s.firstWaveAddObjectIDs)
		}
		return transition, nil
	}
	if transition.IsLeaderDefeated && s.isLeaderDeferred && !s.isFinalWaveAdmitted {
		transition.NextWaveActorCount = s.finalWaveCount()
		transition.NextWaveOrdinal = s.preWaveCount + 2
	}
	if (!s.isLeaderDeferred || s.isFinalWaveAdmitted) &&
		s.leaderHitPoint == 0 && len(s.liveObjectIDs) == 0 {
		s.phase = PhaseComplete
		transition.IsComplete = true
	}
	return transition, nil
}

func (s *Session) CanAdmitSecondWave(plans []zonenpc.SpawnPlan) error {
	if s == nil {
		return errors.New("boss second wave: nil session")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.canAdmitSecondWave(plans)
}

func (s *Session) canAdmitSecondWave(plans []zonenpc.SpawnPlan) error {
	if !s.isLeaderDeferred || !s.isFollowupRequested || s.isFinalWaveAdmitted || len(plans) == 0 {
		return errors.New("boss wave unavailable")
	}
	if s.isLeaderAdmitted {
		if s.phase != PhaseActive || len(plans) != s.finalWaveCount() {
			return errors.New("boss reinforcement wave invalid")
		}
	} else {
		if s.phase != PhaseArming || len(s.liveObjectIDs) != 0 {
			return errors.New("boss wave not requested")
		}
		if s.preWaveCount == s.preWaveTarget {
			if len(plans) != 1 || !plans[0].IsEqual(s.plans[0]) {
				return errors.New("boss leader changed")
			}
			return nil
		}
		if len(plans) != len(s.firstWaveAddObjectIDs) {
			return errors.New("boss opening wave count invalid")
		}
	}
	for index, plan := range plans {
		if plan.IsBoss || plan.ObjectID <= s.plans[len(s.plans)-1].ObjectID ||
			!strings.EqualFold(plan.MarkerSetName, s.publication.MarkerSetName) {
			return fmt.Errorf("boss wave plan[%d]: invalid", index)
		}
	}
	return nil
}

func (s *Session) AdmitSecondWave(plans []zonenpc.SpawnPlan) error {
	err := s.AdmitSecondWavePlans(plans, plans)
	if err != nil {
		return fmt.Errorf("secondWavePlans: %w", err)
	}
	return nil
}

func (s *Session) AdmitSecondWavePlans(plans, admittedPlans []zonenpc.SpawnPlan) error {
	if s == nil {
		return errors.New("boss second wave: nil session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.canAdmitSecondWave(plans)
	if err != nil {
		return fmt.Errorf("waveArmedCheck: %w", err)
	}
	err = validateCanonicalPlans(plans, admittedPlans)
	if err != nil {
		return fmt.Errorf("waveAdmittedCheck: %w", err)
	}
	for _, plan := range admittedPlans {
		s.liveObjectIDs[plan.ObjectID] = true
		if plan.IsBoss {
			s.plans[0] = plan.Clone()
		} else {
			s.plans = append(s.plans, plan.Clone())
		}
	}
	switch {
	case plans[0].IsBoss:
		s.isLeaderAdmitted = true
	case s.isLeaderAdmitted:
		s.isFinalWaveAdmitted = true
	default:
		s.preWaveCount++
	}
	s.phase = PhaseActive
	return nil
}

func validateCanonicalPlans(plans, admittedPlans []zonenpc.SpawnPlan) error {
	if len(plans) != len(admittedPlans) {
		return errors.New("admitted actor count changed")
	}
	for index, plan := range plans {
		admitted := admittedPlans[index]
		if admitted.ObjectID != plan.ObjectID || admitted.NounName != plan.NounName ||
			admitted.OwnerObjectID != plan.OwnerObjectID || admitted.IsBoss != plan.IsBoss ||
			admitted.IsCaptain != plan.IsCaptain || admitted.LocusID != plan.LocusID ||
			admitted.MarkerSetName != plan.MarkerSetName || !zonegeometry.IsFinite(admitted.Position) {
			return fmt.Errorf("admitted actor[%d] identity or position invalid", index)
		}
	}
	return nil
}

func (s *Session) LeaderPlan() (zonenpc.SpawnPlan, bool) {
	if s == nil {
		return zonenpc.SpawnPlan{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.plans) == 0 || !s.plans[0].IsBoss {
		return zonenpc.SpawnPlan{}, false
	}
	return s.plans[0], true
}

func (s *Session) IsLeaderDeferred() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.isLeaderDeferred
}

func (s *Session) Publication() (game.CampaignDirectorPublication, bool) {
	if s == nil {
		return game.CampaignDirectorPublication{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.publication.TriggerMarkerID == 0 {
		return game.CampaignDirectorPublication{}, false
	}
	return clonePublication(s.publication), true
}

func (s *Session) Identity() (zonenpc.BossIdentity, bool) {
	if s == nil {
		return zonenpc.BossIdentity{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.plans) == 0 || !s.plans[0].BossIdentity.IsKnown {
		return zonenpc.BossIdentity{}, false
	}
	return s.plans[0].BossIdentity, true
}

func (s *Session) IsDormant() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.phase == PhaseDormant
}

func (s *Session) ReserveBeamOut() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.phase != PhaseComplete || s.isBeamOutReserved || s.isBeamOutCommitted {
		return false
	}
	s.isBeamOutReserved = true
	return true
}

func (s *Session) RollbackBeamOut() error {
	if s == nil {
		return errors.New("boss beam rollback: nil session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.isBeamOutReserved || s.isBeamOutCommitted {
		return errors.New("boss beam rollback: invalid")
	}
	s.isBeamOutReserved = false
	return nil
}

func (s *Session) CommitBeamOut() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.isBeamOutReserved || s.isBeamOutCommitted {
		return false
	}
	s.isBeamOutReserved = false
	s.isBeamOutCommitted = true
	return true
}

// CommitOutcome records the shared encounter transition after any member has
// entered their personal result flow. It is idempotent so other members can
// complete their own result transactions independently.
func (s *Session) CommitOutcome() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.phase != PhaseComplete {
		return false
	}
	s.isBeamOutReserved = false
	s.isBeamOutCommitted = true
	return true
}

func (s *Session) IsBeamOutCommitted() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.isBeamOutCommitted
}

func (s *Session) ReservedBeamOutBossObjectID() (uint32, bool) {
	if s == nil {
		return 0, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.phase != PhaseComplete || !s.isBeamOutReserved ||
		s.isBeamOutCommitted || s.leaderObjectID == 0 {
		return 0, false
	}
	return s.leaderObjectID, true
}

func (s *Session) CompleteForDeveloper() (uint32, error) {
	if s == nil {
		return 0, errors.New("boss developer completion unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leaderObjectID == 0 ||
		(s.phase != PhaseArming && s.phase != PhaseActive) ||
		s.isBeamOutReserved || s.isBeamOutCommitted {
		return 0, errors.New("boss developer completion unavailable")
	}
	s.complete(s.leaderObjectID)
	return s.leaderObjectID, nil
}

func (s *Session) CompleteWithLeader(leaderObjectID uint32) error {
	if s == nil || leaderObjectID == 0 {
		return errors.New("boss victory unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.complete(leaderObjectID)
	return nil
}

func (s *Session) complete(leaderObjectID uint32) {
	s.phase = PhaseComplete
	if s.leaderObjectID != leaderObjectID {
		s.displayedBossObjectID = 0
		s.isDisplayedBossSet = false
	}
	s.leaderObjectID = leaderObjectID
	s.leaderHitPoint = 0
	s.liveObjectIDs = make(map[uint32]bool)
	s.isFollowupRequested = true
	s.isLeaderAdmitted = true
	s.isBeamOutReserved = false
	s.isBeamOutCommitted = false
}

func (s *Session) Replace(candidate *Session) error {
	if s == nil || candidate == nil {
		return errors.New("boss replace: nil session")
	}
	if s == candidate {
		return nil
	}
	candidate.mu.RLock()
	clone := candidate.clone()
	candidate.mu.RUnlock()
	s.mu.Lock()
	s.restore(clone)
	s.mu.Unlock()
	return nil
}

func (s *Session) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.clone()
}

// SetDisplayedBoss changes only the director's reflected boss object. The
// encounter's leader and completion tracking retain their own identity.
func (s *Session) SetDisplayedBoss(leaderObjectID, objectID uint32) bool {
	if s == nil || leaderObjectID == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leaderObjectID != leaderObjectID ||
		(s.isDisplayedBossSet && s.displayedBossObjectID == objectID) {
		return false
	}
	s.displayedBossObjectID, s.isDisplayedBossSet = objectID, true
	return true
}

func (s *Session) DisplayedBoss(leaderObjectID uint32) uint32 {
	if s == nil {
		return leaderObjectID
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.leaderObjectID == leaderObjectID && s.isDisplayedBossSet {
		return s.displayedBossObjectID
	}
	return leaderObjectID
}

// LiveAddObjectIDs excludes the leader, which has its own pursuit recovery.
func (e *Session) LiveAddObjectIDs() []uint32 {
	if e == nil {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.phase != PhaseActive && e.phase != PhaseArming {
		return nil
	}
	ids := make([]uint32, 0, len(e.liveObjectIDs))
	for id := range e.liveObjectIDs {
		if id != e.leaderObjectID {
			ids = append(ids, id)
		}
	}
	return ids
}

func (s *Session) clone() Snapshot {
	liveObjectIDs := make([]uint32, 0, len(s.liveObjectIDs))
	for objectID := range s.liveObjectIDs {
		liveObjectIDs = append(liveObjectIDs, objectID)
	}
	slices.Sort(liveObjectIDs)
	firstWaveAddObjectIDs := make([]uint32, 0, len(s.firstWaveAddObjectIDs))
	for objectID := range s.firstWaveAddObjectIDs {
		firstWaveAddObjectIDs = append(firstWaveAddObjectIDs, objectID)
	}
	slices.Sort(firstWaveAddObjectIDs)
	return Snapshot{
		Phase: s.phase, IsInitialChain: s.isInitialChain,
		IsLeaderDeferred: s.isLeaderDeferred,
		Publication:      clonePublication(s.publication), LeaderObjectID: s.leaderObjectID,
		DisplayedBossObjectID: s.displayedBossObjectID, IsDisplayedBossSet: s.isDisplayedBossSet,
		LeaderHitPoint:        s.leaderHitPoint,
		Plans:                 append([]zonenpc.SpawnPlan(nil), s.plans...),
		LiveObjectIDs:         liveObjectIDs,
		FirstWaveAddObjectIDs: firstWaveAddObjectIDs,
		PreWaveTarget:         s.preWaveTarget, PreWaveCount: s.preWaveCount,
		IsFinalWaveAdmitted:   s.isFinalWaveAdmitted,
		IsSecondWaveRequested: s.isFollowupRequested,
		IsSecondWaveAdmitted:  s.isLeaderAdmitted,
		IsBeamOutReserved:     s.isBeamOutReserved,
		IsBeamOutCommitted:    s.isBeamOutCommitted,
	}
}

func (s *Session) restore(snapshot Snapshot) {
	s.phase = snapshot.Phase
	s.isInitialChain = snapshot.IsInitialChain
	s.isLeaderDeferred = snapshot.IsLeaderDeferred
	s.publication = clonePublication(snapshot.Publication)
	s.leaderObjectID = snapshot.LeaderObjectID
	s.displayedBossObjectID = snapshot.DisplayedBossObjectID
	s.isDisplayedBossSet = snapshot.IsDisplayedBossSet
	s.leaderHitPoint = snapshot.LeaderHitPoint
	s.plans = append([]zonenpc.SpawnPlan(nil), snapshot.Plans...)
	s.liveObjectIDs = make(map[uint32]bool, len(snapshot.LiveObjectIDs))
	for _, objectID := range snapshot.LiveObjectIDs {
		s.liveObjectIDs[objectID] = true
	}
	s.firstWaveAddObjectIDs = make(
		map[uint32]bool, len(snapshot.FirstWaveAddObjectIDs),
	)
	for _, objectID := range snapshot.FirstWaveAddObjectIDs {
		s.firstWaveAddObjectIDs[objectID] = true
	}
	s.preWaveTarget, s.preWaveCount = snapshot.PreWaveTarget, snapshot.PreWaveCount
	s.isFinalWaveAdmitted = snapshot.IsFinalWaveAdmitted
	s.isFollowupRequested = snapshot.IsSecondWaveRequested
	s.isLeaderAdmitted = snapshot.IsSecondWaveAdmitted
	s.isBeamOutReserved = snapshot.IsBeamOutReserved
	s.isBeamOutCommitted = snapshot.IsBeamOutCommitted
}

func isInitialPublication(publication game.CampaignDirectorPublication) bool {
	return IsInitialTriggerEvent(publication) && publication.CallbackName == InitialTriggerCallback
}

func isGenericCallback(callbackName string) bool {
	return callbackName == genericTriggerCallback ||
		callbackName == zonecallback.CatalystUnlock ||
		callbackName == zonecallback.OverdriveUnlock
}

func clonePublication(
	publication game.CampaignDirectorPublication,
) game.CampaignDirectorPublication {
	publication.Listeners = append(
		[]game.CampaignDirectorListenerPublication(nil),
		publication.Listeners...,
	)
	return publication
}
