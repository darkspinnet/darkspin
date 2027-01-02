package npc

import (
	"errors"
	"fmt"
	"maps"
	"time"
)

type status struct {
	persistentResurrectReadyAt   time.Time
	affixResurrectionEffectEnd   time.Time
	controlHistories             [controlCategoryCount]controlHistory
	beastVulnerability           BeastVulnerability
	basicModifiers               map[BasicModifierKey]BasicModifier
	repairBlockedUntil           time.Time
	stealthReadyAt               time.Time
	mendingHealReadyAt           time.Time
	mendingEntangleReadyAt       time.Time
	fastSwipeReadyAt             time.Time
	ruptionMeleeReadyAt          time.Time
	citadelHomingStunReadyAt     time.Time
	citadelMeleeReadyAt          time.Time
	cannonatorShotReadyAt        time.Time
	cannonatorMeleeReadyAt       time.Time
	nomadSnipeSlowReadyAt        time.Time
	hasterBuffReadyAt            time.Time
	hasterShotReadyAt            time.Time
	grendelHeadbuttReadyAt       time.Time
	thornDartReadyAt             time.Time
	supportCooldownDeadlines     [supportCooldownSlotCount]time.Time
	ghostChargerPoseReadyAt      time.Time
	rayKillerBuffReadyAt         time.Time
	rayKillerShotReadyAt         time.Time
	mongrelDistractionReadyAt    time.Time
	packCowerReadyAt             time.Time
	swiftMovementSpeedBuff       float32
	areaShiftExpiresAt           time.Time
	absorptionShieldAmount       float32
	absorptionShieldMaximum      float32
	absorptionShieldReadyAt      time.Time
	isDynosphereShield           bool
	absorptionShieldRecharge     time.Duration
	carapaceDamageMaximum        float32
	banishExpiresAt              time.Time
	banishModifiers              map[uint32]time.Time
	afflictionExpiresAt          time.Time
	curseExpiresAt               time.Time
	curseDamage                  CurseDamageProfile
	damageTakenIncrease          float32
	damageVulnerabilityOwner     uint32
	physicalTakenFlat            float32
	physicalVulnerabilityEnd     time.Time
	damageReduction              float32
	damageReductionEnd           time.Time
	verdanthShieldExpiresAt      time.Time
	energyTakenIncrease          float32
	energyVulnerabilityOwner     uint32
	energyVulnerabilityEnd       time.Time
	energyVulnerabilityModifiers map[uint32]energyVulnerabilityModifier
	healingReduction             float32
	healingReductionEnd          time.Time
	hasteExpiresAt               time.Time
	hasteAttackSpeed             float32
	hasteCooldownReduction       float32
	hasteMovementSpeedBuff       float32
	hasteActionProfile           ActionProfile
	isHasteActionKnown           bool
	isHasteProfileStored         bool
	energyBuffExpiresAt          time.Time
	energyDamageIncrease         float32
	fearExpiresAt                time.Time
	fearSpeedExpiresAt           time.Time
	forcedJumpExpiresAt          time.Time
	binaryDisplacementExpiresAt  time.Time
	binaryDisplacementInstanceID uint32
	intangibleExpiresAt          time.Time
	damageImmunityEnd            time.Time
	chargeProtectionEnd          time.Time
	munchExpiresAt               time.Time
	munchDamageIncrease          float32
	munchStack                   uint32
	ragetuskEnrage               RagetuskEnrage
	polarisBlinkDamage           float32
	oozeBaseGraphicsScale        float32
	oozeBaseMaximumHitPoint      float32
	oozeGrowthDamageIncrease     float32
	oozeGrowthStack              uint32
	oozeGrowthReadyTimestamp     uint64
	corpseConsumerCount          uint32
	isCorpseFading               bool
	isCorpseFadePublished        bool
	isAffixAuraSourceRetired     bool
	isStealthed                  bool
	isHauntInitialized           bool
	rootExpiresAt                time.Time
	rootModifiers                map[uint32]time.Time
	terrifyFreezes               map[uint32]time.Time
	bioEntangleExpiresAt         time.Time
	bioEntangleInstanceID        uint32
	supportHealerRootExpiresAt   time.Time
	supportHealerRootInstanceID  uint32
	silenceExpiresAt             time.Time
	silenceModifiers             map[uint32]time.Time
	auraSilences                 map[uint32]time.Time
	sleepExpiresAt               time.Time
	sleepModifiers               map[uint32]time.Time
	auraSleeps                   map[uint32]time.Time
	slowExpiresAt                time.Time
	slowMovementScale            float32
	slowAttackScale              float32
	slowModifiers                map[uint32]slowModifier
	publishedSlowMovementScale   float32
	isFearSpeedPublished         bool
	stunGeneration               uint64
	stunExpiresAt                time.Time
	stunModifiers                map[uint32]time.Time
	gravityStorms                map[uint32]time.Time
	timeStopModifiers            map[uint32]time.Time
	tauntExpiresAt               time.Time
	tauntTargetObjectID          uint32
}

const unstoppableModifierName = "Unstoppable_NPCAffixModifier"

// ClearCorpseStatuses discards live combat state without changing the corpse's
// consumers, fade lifecycle, encounter identity, or resurrection bookkeeping.
func (e *Session) ClearCorpseStatuses(objectID uint32) {
	if e == nil || objectID == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	corpse, isFound := e.npcs[objectID]
	if !isFound || !corpse.IsDefeated {
		return
	}
	corpse.status = status{
		corpseConsumerCount:      corpse.status.corpseConsumerCount,
		isCorpseFading:           corpse.status.isCorpseFading,
		isCorpseFadePublished:    corpse.status.isCorpseFadePublished,
		isAffixAuraSourceRetired: corpse.status.isAffixAuraSourceRetired,
	}
	corpse.IsTurtleActive = false
	e.npcs[objectID] = corpse
}

func (s *Session) HasDebuff(objectID uint32, at time.Time) bool {
	if s == nil || objectID == 0 || at.IsZero() {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated || !npc.IsPublished {
		return false
	}
	status := npc.status
	for _, modifier := range status.basicModifiers {
		if modifier.IsDebuff() && at.Before(modifier.ActiveUntil) {
			return true
		}
	}
	return at.Before(status.banishEnd()) ||
		at.Before(status.afflictionExpiresAt) ||
		at.Before(status.curseExpiresAt) ||
		status.damageTakenIncrease > 0 ||
		at.Before(status.physicalVulnerabilityEnd) || at.Before(status.beastVulnerability.ExpiresAt) ||
		status.energyVulnerabilityIncrease(at) > 0 ||
		at.Before(status.healingReductionEnd) ||
		at.Before(status.fearExpiresAt) ||
		at.Before(status.rootEnd()) || at.Before(status.bioEntangleExpiresAt) || at.Before(status.supportHealerRootExpiresAt) ||
		at.Before(status.silenceEnd()) ||
		at.Before(status.sleepEnd()) ||
		at.Before(status.slowEnd()) ||
		at.Before(controlEnd(status.stunExpiresAt, status.stunModifiers)) ||
		at.Before(controlEnd(time.Time{}, status.gravityStorms)) ||
		at.Before(status.tauntExpiresAt)
}

func (s *Session) PurgeDebuffs(objectID uint32) bool {
	if s == nil || objectID == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated || !npc.IsPublished {
		return false
	}
	status := &npc.status
	status.basicModifiers = maps.Clone(status.basicModifiers)
	isBasicPurged := false
	for key, modifier := range status.basicModifiers {
		if key.Kind == BasicModifierPummel {
			isBasicPurged = isBasicPurged || !modifier.ActiveUntil.IsZero()
			modifier.ActiveUntil = time.Time{}
			status.basicModifiers[key] = modifier
		}
		if modifier.IsDebuff() {
			delete(status.basicModifiers, key)
			isBasicPurged = true
		}
	}
	isPurged := !status.banishExpiresAt.IsZero() || len(status.banishModifiers) != 0 ||
		!status.afflictionExpiresAt.IsZero() ||
		!status.curseExpiresAt.IsZero() ||
		status.damageTakenIncrease > 0 ||
		!status.physicalVulnerabilityEnd.IsZero() || !status.beastVulnerability.ExpiresAt.IsZero() ||
		!status.energyVulnerabilityEnd.IsZero() || len(status.energyVulnerabilityModifiers) != 0 ||
		!status.healingReductionEnd.IsZero() ||
		!status.fearExpiresAt.IsZero() ||
		!status.rootExpiresAt.IsZero() || len(status.rootModifiers) != 0 || !status.bioEntangleExpiresAt.IsZero() || !status.supportHealerRootExpiresAt.IsZero() ||
		!status.silenceExpiresAt.IsZero() || len(status.silenceModifiers) != 0 || len(status.auraSilences) != 0 ||
		!status.sleepExpiresAt.IsZero() || len(status.sleepModifiers) != 0 || len(status.auraSleeps) != 0 ||
		!status.slowExpiresAt.IsZero() || len(status.slowModifiers) != 0 ||
		!status.stunExpiresAt.IsZero() || len(status.stunModifiers) != 0 || len(status.gravityStorms) != 0 ||
		!status.tauntExpiresAt.IsZero() || isBasicPurged
	if !isPurged {
		return false
	}
	status.banishExpiresAt = time.Time{}
	status.banishModifiers = nil
	status.afflictionExpiresAt = time.Time{}
	status.curseExpiresAt = time.Time{}
	status.curseDamage = CurseDamageProfile{}
	status.damageTakenIncrease = 0
	status.damageVulnerabilityOwner = 0
	status.beastVulnerability = BeastVulnerability{}
	status.physicalTakenFlat = 0
	status.physicalVulnerabilityEnd = time.Time{}
	status.energyTakenIncrease = 0
	status.energyVulnerabilityOwner = 0
	status.energyVulnerabilityEnd = time.Time{}
	status.energyVulnerabilityModifiers = nil
	status.healingReduction = 0
	status.healingReductionEnd = time.Time{}
	status.fearExpiresAt = time.Time{}
	status.fearSpeedExpiresAt = time.Time{}
	status.rootExpiresAt = time.Time{}
	status.rootModifiers = nil
	status.terrifyFreezes = nil
	status.bioEntangleExpiresAt = time.Time{}
	status.bioEntangleInstanceID = 0
	status.supportHealerRootExpiresAt = time.Time{}
	status.supportHealerRootInstanceID = 0
	status.silenceExpiresAt = time.Time{}
	status.silenceModifiers = nil
	status.auraSilences = nil
	status.sleepExpiresAt = time.Time{}
	status.sleepModifiers = nil
	status.auraSleeps = nil
	status.slowExpiresAt = time.Time{}
	status.slowMovementScale = 0
	status.slowAttackScale = 0
	status.slowModifiers = nil
	status.stunExpiresAt = time.Time{}
	status.stunModifiers = nil
	status.gravityStorms = nil
	status.timeStopModifiers = nil
	status.tauntExpiresAt = time.Time{}
	status.tauntTargetObjectID = 0
	s.npcs[objectID] = npc
	return true
}

// IsGambitTargetAllowed keeps explicit taunt ownership authoritative when an
// attack gambit selects a recipient independently of the threat list.
func (e Snapshot) IsGambitTargetAllowed(targetObjectID uint32, at time.Time) bool {
	return e.TargetObjectID == targetObjectID || !at.Before(e.status.tauntExpiresAt)
}

func (s *Session) ApplyStealth(objectID uint32) error {
	if s == nil || objectID == 0 {
		return errors.New("invalid npc stealth")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated || !npc.IsPublished || npc.Plan.IsFixture {
		return fmt.Errorf("npcStealthMissing: %d", objectID)
	}
	npc.status.isStealthed = true
	s.npcs[objectID] = npc
	return nil
}

func (s *Session) ClearStealth(objectID uint32) {
	if s == nil || objectID == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || !npc.status.isStealthed {
		return
	}
	npc.status.isStealthed = false
	s.npcs[objectID] = npc
}

func (s *Session) IsStealthed(objectID uint32) bool {
	if s == nil || objectID == 0 {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	npc, isFound := s.npcs[objectID]
	return isFound && !npc.IsDefeated && npc.IsPublished && npc.status.isStealthed
}

func (s *Session) ApplyTaunt(
	objectID uint32, target Target, expiresAt time.Time,
) (Snapshot, error) {
	if s == nil || objectID == 0 || target.ObjectID == 0 || !target.IsAlive ||
		target.Faction == FactionUnknown || expiresAt.IsZero() {
		return Snapshot{}, errors.New("invalid npc taunt")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated || !npc.IsPublished || npc.Plan.IsFixture ||
		npc.Faction == target.Faction {
		return Snapshot{}, fmt.Errorf("npcTauntMissing: %d", objectID)
	}
	if npc.ControlImmunity(time.Now()).Taunt > 0 {
		return npc, nil
	}
	npc.TargetObjectID = target.ObjectID
	npc.TargetFaction = target.Faction
	npc.TargetOwner = target.Owner
	npc.IsActionStarted = false
	npc.ActionOwner = ActionOwner{}
	npc.status.tauntExpiresAt = expiresAt
	npc.status.tauntTargetObjectID = target.ObjectID
	s.npcs[objectID] = npc
	return npc, nil
}

func (s *Session) ClearTaunt(
	objectID uint32, targetObjectID uint32, expiresAt time.Time,
) {
	if s == nil || objectID == 0 || targetObjectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.tauntTargetObjectID != targetObjectID ||
		npc.status.tauntExpiresAt != expiresAt {
		return
	}
	npc.status.tauntExpiresAt = time.Time{}
	npc.status.tauntTargetObjectID = 0
	s.npcs[objectID] = npc
}

func (s *Session) ExpireTaunt(
	objectID uint32, targetObjectID uint32, expiresAt time.Time,
) (Snapshot, bool) {
	if s == nil || objectID == 0 || targetObjectID == 0 || expiresAt.IsZero() {
		return Snapshot{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.tauntTargetObjectID != targetObjectID ||
		npc.status.tauntExpiresAt != expiresAt {
		return Snapshot{}, false
	}
	npc.status.tauntExpiresAt = time.Time{}
	npc.status.tauntTargetObjectID = 0
	if npc.TargetObjectID == targetObjectID {
		queueSubsequentAggro(&npc)
		npc.TargetObjectID = 0
		npc.TargetFaction = FactionUnknown
		npc.TargetOwner = ActionOwner{}
		npc.IsActionStarted = false
		npc.ActionOwner = ActionOwner{}
	}
	s.npcs[objectID] = npc
	return npc, true
}

func (s *Session) ApplyHealingReduction(
	objectID uint32, reduction float32, expiresAt time.Time,
) error {
	if s == nil || objectID == 0 || reduction <= 0 || reduction >= 1 ||
		expiresAt.IsZero() {
		return errors.New("invalid npc healing reduction")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcHealingReductionMissing: %d", objectID)
	}
	if isStatusBlockedByShield(npc) {
		return nil
	}
	if npc.status.healingReductionEnd.Before(expiresAt) {
		npc.status.healingReduction = reduction
		npc.status.healingReductionEnd = expiresAt
		s.npcs[objectID] = npc
	}
	return nil
}

func (s *Session) ClearHealingReduction(
	objectID uint32, expiresAt time.Time,
) {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.healingReductionEnd != expiresAt {
		return
	}
	npc.status.healingReduction = 0
	npc.status.healingReductionEnd = time.Time{}
	s.npcs[objectID] = npc
}

func (s *Session) ApplySlow(
	objectID uint32, expiresAt time.Time,
	movementScale float32, attackScale float32,
) error {
	if s == nil || objectID == 0 || expiresAt.IsZero() ||
		movementScale <= 0 || movementScale > 1 ||
		attackScale <= 0 || attackScale > 1 {
		return errors.New("invalid npc slow")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcSlowMissing: %d", objectID)
	}
	if npc.BlocksControlModifier("slow", time.Now()) {
		return nil
	}
	if npc.status.slowExpiresAt.Before(expiresAt) {
		npc.status.slowExpiresAt = expiresAt
		npc.status.slowMovementScale = movementScale
		npc.status.slowAttackScale = attackScale
		s.npcs[objectID] = npc
	}
	return nil
}

func (s *Session) ClearSlow(objectID uint32, expiresAt time.Time) {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.slowExpiresAt != expiresAt {
		return
	}
	npc.status.slowExpiresAt = time.Time{}
	npc.status.slowMovementScale = 0
	npc.status.slowAttackScale = 0
	s.npcs[objectID] = npc
}

type SlowScales struct {
	Movement float32
	Attack   float32
}

func (s *Session) slowScales(
	objectID uint32, at time.Time,
) SlowScales {
	if s == nil || objectID == 0 || at.IsZero() {
		return SlowScales{Movement: 1, Attack: 1}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return SlowScales{Movement: 1, Attack: 1}
	}
	return npc.SlowScalesAt(at, 0)
}

func (s *Session) SlowProfile(objectID uint32, at time.Time) (float32, float32) {
	scales := s.slowScales(objectID, at)
	return scales.Movement, scales.Attack
}

func (s *Session) SlowMovementScale(objectID uint32, at time.Time) float32 {
	return s.slowScales(objectID, at).Movement
}

// CommitSlowMovementPublication records the factor reflected to native
// locomotion. Zero is the initial, unmodified spawn presentation.
func (e *Session) CommitSlowMovementPublication(objectID uint32, scale float32, isFearSpeedActive bool) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	npc, isFound := e.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return false
	}
	previousScale := npc.status.publishedSlowMovementScale
	if previousScale == 0 {
		previousScale = 1
	}
	if previousScale == scale && npc.status.isFearSpeedPublished == isFearSpeedActive {
		return false
	}
	npc.status.publishedSlowMovementScale = scale
	npc.status.isFearSpeedPublished = isFearSpeedActive
	e.npcs[objectID] = npc
	return true
}

func (s *Session) ApplyHaste(
	objectID uint32, expiresAt time.Time, attackSpeed float32,
	cooldownReduction float32, movementSpeedBuff float32,
) error {
	if s == nil || objectID == 0 || expiresAt.IsZero() || attackSpeed <= 0 ||
		cooldownReduction <= 0 || cooldownReduction >= 1 || movementSpeedBuff <= 0 {
		return errors.New("invalid npc haste")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated || !npc.IsPublished {
		return fmt.Errorf("npcHasteMissing: %d", objectID)
	}
	npc.status.hasteExpiresAt = expiresAt
	npc.status.hasteAttackSpeed = attackSpeed
	npc.status.hasteCooldownReduction = cooldownReduction
	npc.status.hasteMovementSpeedBuff = movementSpeedBuff
	npc.refreshHasteProfile(time.Now())
	s.npcs[objectID] = npc
	return nil
}

func (s *Session) ClearHaste(objectID uint32, expiresAt time.Time) {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.hasteExpiresAt != expiresAt {
		return
	}
	npc.status.hasteExpiresAt = time.Time{}
	npc.status.hasteAttackSpeed = 0
	npc.status.hasteCooldownReduction = 0
	npc.status.hasteMovementSpeedBuff = 0
	npc.refreshHasteProfile(time.Now())
	s.npcs[objectID] = npc
}

func (e Snapshot) IsZelemHasted(at time.Time) bool {
	return at.Before(e.status.hasteExpiresAt)
}

func (s *Session) HasteProfile(
	objectID uint32, at time.Time,
) (float32, float32, float32) {
	if s == nil || objectID == 0 || at.IsZero() {
		return 0, 0, 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return 0, 0, 0
	}
	basic := npc.status.basicHaste(at)
	if !at.Before(npc.status.hasteExpiresAt) {
		return basic, 0, basic
	}
	return npc.status.hasteAttackSpeed + basic,
		npc.status.hasteCooldownReduction,
		npc.status.hasteMovementSpeedBuff + basic
}

func (s *Session) ApplyIntangible(objectID uint32, expiresAt time.Time) error {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return errors.New("invalid npc intangible")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcIntangibleMissing: %d", objectID)
	}
	if npc.status.intangibleExpiresAt.Before(expiresAt) {
		npc.status.intangibleExpiresAt = expiresAt
		s.npcs[objectID] = npc
	}
	return nil
}

func (s *Session) ApplyChargeProtection(objectID uint32, expiresAt time.Time) error {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return errors.New("invalid npc charge protection")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcChargeProtectionMissing: %d", objectID)
	}
	if npc.status.chargeProtectionEnd.Before(expiresAt) {
		npc.status.chargeProtectionEnd = expiresAt
		npc.IsNavigationCollisionEnabled = false
		s.npcs[objectID] = npc
	}
	return nil
}

func (s *Session) ClearChargeProtection(objectID uint32) {
	if s == nil || objectID == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound {
		return
	}
	npc.status.chargeProtectionEnd = time.Time{}
	npc.IsNavigationCollisionEnabled = true
	s.npcs[objectID] = npc
}

func (s *Session) ExpireChargeProtection(
	objectID uint32, expiresAt time.Time,
) {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.chargeProtectionEnd != expiresAt {
		return
	}
	npc.status.chargeProtectionEnd = time.Time{}
	npc.IsNavigationCollisionEnabled = true
	s.npcs[objectID] = npc
}

func (s *Session) ClearIntangible(objectID uint32, expiresAt time.Time) {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.intangibleExpiresAt != expiresAt {
		return
	}
	npc.status.intangibleExpiresAt = time.Time{}
	s.npcs[objectID] = npc
}

func (s *Session) IntangibleRemaining(
	objectID uint32, at time.Time,
) time.Duration {
	if s == nil || objectID == 0 || at.IsZero() {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return 0
	}
	return max(time.Duration(0), npc.intangibleExpiry().Sub(at))
}

// IsIntangibleAt distinguishes collision pass-through from damage immunity.
// Build 103's projectile creature filter at 0xA2F7F0 reads Intangible (29).
func (e Snapshot) IsIntangibleAt(at time.Time) bool {
	return e.Plan.isInvisibleBeforeAggro() || !at.IsZero() && at.Before(e.intangibleExpiry())
}

func (e Snapshot) intangibleExpiry() time.Time {
	if e.status.intangibleExpiresAt.Before(e.cinematic.intangibleUntil) {
		return e.cinematic.intangibleUntil
	}
	return e.status.intangibleExpiresAt
}

func (s *Session) ApplyDamageVulnerability(
	objectID uint32, sourceObjectID uint32, increase float32,
) error {
	if s == nil || objectID == 0 || sourceObjectID == 0 || increase <= 0 {
		return errors.New("invalid npc damage vulnerability")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcVulnerabilityMissing: %d", objectID)
	}
	if isStatusBlockedByShield(npc) {
		return nil
	}
	npc.status.damageVulnerabilityOwner = sourceObjectID
	npc.status.damageTakenIncrease = increase
	s.npcs[objectID] = npc
	return nil
}

func (s *Session) ApplyDamageReduction(
	objectID uint32, reduction float32, expiresAt time.Time,
) error {
	if s == nil || objectID == 0 || reduction <= 0 || reduction >= 1 ||
		expiresAt.IsZero() {
		return errors.New("invalid npc damage reduction")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcReductionMissing: %d", objectID)
	}
	if npc.status.damageReductionEnd.After(expiresAt) {
		return nil
	}
	npc.status.damageReduction = reduction
	npc.status.damageReductionEnd = expiresAt
	s.npcs[objectID] = npc
	return nil
}

func (s *Session) ClearDamageReduction(
	objectID uint32, expiresAt time.Time,
) {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.damageReductionEnd != expiresAt {
		return
	}
	npc.status.damageReduction = 0
	npc.status.damageReductionEnd = time.Time{}
	s.npcs[objectID] = npc
}

func (s *Session) ClearDamageVulnerability(
	objectID uint32, sourceObjectID uint32,
) {
	if s == nil || objectID == 0 || sourceObjectID == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.damageVulnerabilityOwner != sourceObjectID {
		return
	}
	npc.status.damageVulnerabilityOwner = 0
	npc.status.damageTakenIncrease = 0
	s.npcs[objectID] = npc
}

func (s *Session) ApplyPhysicalDamageVulnerability(
	objectID uint32, increase float32, expiresAt time.Time,
) error {
	if s == nil || objectID == 0 || increase <= 0 || expiresAt.IsZero() {
		return errors.New("invalid npc physical vulnerability")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcPhysicalVulnerabilityMissing: %d", objectID)
	}
	if isStatusBlockedByShield(npc) {
		return nil
	}
	if npc.status.physicalVulnerabilityEnd.Before(expiresAt) {
		npc.status.physicalTakenFlat = increase
		npc.status.physicalVulnerabilityEnd = expiresAt
		s.npcs[objectID] = npc
	}
	return nil
}

func (s *Session) ClearPhysicalDamageVulnerability(
	objectID uint32, expiresAt time.Time,
) {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.physicalVulnerabilityEnd != expiresAt {
		return
	}
	npc.status.physicalTakenFlat = 0
	npc.status.physicalVulnerabilityEnd = time.Time{}
	s.npcs[objectID] = npc
}

func (s *Session) ApplyEnergyDamageVulnerability(
	objectID uint32, sourceObjectID uint32, increase float32, expiresAt time.Time,
) error {
	if s == nil || objectID == 0 || sourceObjectID == 0 || increase <= 0 ||
		expiresAt.IsZero() {
		return errors.New("invalid npc energy vulnerability")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcEnergyVulnerabilityMissing: %d", objectID)
	}
	if isStatusBlockedByShield(npc) {
		return nil
	}
	npc.status.energyVulnerabilityOwner = sourceObjectID
	npc.status.energyTakenIncrease = increase
	npc.status.energyVulnerabilityEnd = expiresAt
	s.npcs[objectID] = npc
	return nil
}

func (s *Session) ClearEnergyDamageVulnerability(
	objectID uint32, sourceObjectID uint32, expiresAt time.Time,
) {
	if s == nil || objectID == 0 || sourceObjectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.energyVulnerabilityOwner != sourceObjectID ||
		npc.status.energyVulnerabilityEnd != expiresAt {
		return
	}
	npc.status.energyVulnerabilityOwner = 0
	npc.status.energyTakenIncrease = 0
	npc.status.energyVulnerabilityEnd = time.Time{}
	s.npcs[objectID] = npc
}

func (s *Session) ApplySilence(objectID uint32, expiresAt time.Time) error {
	isAdmitted, err := s.AdmitSilence(objectID, time.Now(), expiresAt)
	if err != nil {
		return fmt.Errorf("silenceAdmission: %w", err)
	}
	if !isAdmitted {
		return nil
	}
	return nil
}

func (s *Session) ClearSilence(objectID uint32, expiresAt time.Time) {
	s.clearSimpleStatus(objectID, expiresAt, "silence")
}

func (s *Session) SilenceRemaining(objectID uint32, at time.Time) time.Duration {
	return s.simpleStatusRemaining(objectID, at, "silence")
}

func (s *Session) ApplySleep(objectID uint32, expiresAt time.Time) error {
	return s.applySimpleStatus(objectID, expiresAt, "sleep")
}

func (s *Session) ClearSleep(objectID uint32, expiresAt time.Time) {
	s.clearSimpleStatus(objectID, expiresAt, "sleep")
}

func (s *Session) SleepRemaining(objectID uint32, at time.Time) time.Duration {
	return s.simpleStatusRemaining(objectID, at, "sleep")
}

func (s *Session) applySimpleStatus(
	objectID uint32, expiresAt time.Time, kind string,
) error {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return errors.New("invalid npc status")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcStatusMissing: %d", objectID)
	}
	immunity := npc.ControlImmunity(time.Now())
	if isStatusBlockedByShield(npc) || kind == "sleep" && immunity.Sleep > 0 || kind == "silence" && immunity.Silence > 0 {
		return nil
	}
	if kind == "silence" {
		endDirectionalShield(&npc)
	}
	switch kind {
	case "silence":
		if npc.status.silenceExpiresAt.Before(expiresAt) {
			npc.status.silenceExpiresAt = expiresAt
		}
	case "sleep":
		if npc.status.sleepExpiresAt.Before(expiresAt) {
			npc.status.sleepExpiresAt = expiresAt
		}
	default:
		return errors.New("unsupported npc status")
	}
	s.npcs[objectID] = npc
	return nil
}

func (s *Session) clearSimpleStatus(
	objectID uint32, expiresAt time.Time, kind string,
) {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound {
		return
	}
	switch kind {
	case "silence":
		if npc.status.silenceExpiresAt != expiresAt {
			return
		}
		npc.status.silenceExpiresAt = time.Time{}
	case "sleep":
		if npc.status.sleepExpiresAt != expiresAt {
			return
		}
		npc.status.sleepExpiresAt = time.Time{}
	default:
		return
	}
	s.npcs[objectID] = npc
}

func (s *Session) simpleStatusRemaining(
	objectID uint32, at time.Time, kind string,
) time.Duration {
	if s == nil || objectID == 0 || at.IsZero() {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated || isStatusBlockedByShield(npc) {
		return 0
	}
	expiresAt := time.Time{}
	switch kind {
	case "silence":
		expiresAt = npc.status.silenceEnd()
	case "sleep":
		expiresAt = npc.status.sleepEnd()
	}
	if !at.Before(expiresAt) {
		return 0
	}
	return expiresAt.Sub(at)
}

func (s *Session) ApplyRoot(objectID uint32, expiresAt time.Time) error {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return errors.New("invalid npc root")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcRootMissing: %d", objectID)
	}
	if npc.BlocksControlModifier("root", time.Now()) {
		return nil
	}
	if npc.status.rootExpiresAt.Before(expiresAt) {
		npc.status.rootExpiresAt = expiresAt
		s.npcs[objectID] = npc
	}
	return nil
}

func (s *Session) ClearRoot(objectID uint32, expiresAt time.Time) {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.rootExpiresAt != expiresAt {
		return
	}
	npc.status.rootExpiresAt = time.Time{}
	s.npcs[objectID] = npc
}

func (s *Session) RootRemaining(objectID uint32, at time.Time) time.Duration {
	if s == nil || objectID == 0 || at.IsZero() {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return 0
	}
	cinematicRemaining := max(time.Duration(0), npc.cinematic.immobilizedUntil.Sub(at))
	if isStatusBlockedByShield(npc) ||
		!at.Before(npc.status.rootEnd()) && !at.Before(npc.status.bioEntangleExpiresAt) && !at.Before(npc.status.supportHealerRootExpiresAt) {
		return cinematicRemaining
	}
	expiresAt := npc.status.rootEnd()
	if expiresAt.Before(npc.status.bioEntangleExpiresAt) {
		expiresAt = npc.status.bioEntangleExpiresAt
	}
	if expiresAt.Before(npc.status.supportHealerRootExpiresAt) {
		expiresAt = npc.status.supportHealerRootExpiresAt
	}
	return max(cinematicRemaining, expiresAt.Sub(at))
}

type CurseDamageProfile struct {
	DamageBuff       float32
	PhysicalIncrease float32
	EnergyIncrease   float32
}

// AdmitBanish preserves an existing banish: its Intangible and RejectModifiers
// attributes reject another BanishedModifier before native Unique replacement.
func (s *Session) AdmitBanish(objectID uint32, at, expiresAt time.Time) (bool, error) {
	if s == nil || objectID == 0 || at.IsZero() || !expiresAt.After(at) {
		return false, errors.New("invalid npc banish admission")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return false, fmt.Errorf("npcBanishMissing: %d", objectID)
	}
	if npc.BlocksControlModifier("banish", at) || at.Before(npc.status.banishEnd()) ||
		at.Before(npc.status.intangibleExpiresAt) {
		return false, nil
	}
	endDirectionalShield(&npc)
	npc.status.banishExpiresAt = expiresAt
	s.npcs[objectID] = npc
	return true, nil
}

func (s *Session) ApplyBanish(objectID uint32, expiresAt time.Time) error {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return errors.New("invalid npc banish")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcBanishMissing: %d", objectID)
	}
	if npc.BlocksControlModifier("banish", time.Now()) {
		return nil
	}
	endDirectionalShield(&npc)
	if npc.status.banishExpiresAt.Before(expiresAt) {
		npc.status.banishExpiresAt = expiresAt
	}
	s.npcs[objectID] = npc
	return nil
}

func (s *Session) ClearBanish(objectID uint32, expiresAt time.Time) {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.banishExpiresAt != expiresAt {
		return
	}
	npc.status.banishExpiresAt = time.Time{}
	s.npcs[objectID] = npc
}

func (s *Session) BanishRemaining(objectID uint32, at time.Time) time.Duration {
	if s == nil || objectID == 0 || at.IsZero() {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated || isStatusBlockedByShield(npc) ||
		!at.Before(npc.status.banishEnd()) {
		return 0
	}
	return npc.status.banishEnd().Sub(at)
}

func (s *Session) ApplyStun(objectID uint32, expiresAt time.Time) error {
	isAdmitted, err := s.AdmitStun(objectID, time.Now(), expiresAt)
	if err != nil {
		return fmt.Errorf("stunAdmission: %w", err)
	}
	if !isAdmitted {
		return nil
	}
	return nil
}

func (s *Session) StunRemaining(objectID uint32, at time.Time) time.Duration {
	if s == nil || objectID == 0 || at.IsZero() {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return 0
	}
	transformRemaining := time.Duration(0)
	if npc.IsMutationTransforming() {
		transformRemaining = max(time.Nanosecond, npc.Mutation.Transform.CompleteAt.Sub(at))
	}
	if isStatusBlockedByShield(npc) {
		return max(transformRemaining, npc.status.forcedJumpExpiresAt.Sub(at))
	}
	expiresAt := npc.status.stunEnd()
	if expiresAt.Before(npc.status.banishEnd()) {
		expiresAt = npc.status.banishEnd()
	}
	sleepEnd := npc.status.sleepEnd()
	if expiresAt.Before(sleepEnd) {
		expiresAt = sleepEnd
	}
	if !at.Before(expiresAt) {
		return transformRemaining
	}
	return max(transformRemaining, expiresAt.Sub(at))
}

func (s *Session) ClearStun(objectID uint32, expiresAt time.Time) {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.stunExpiresAt != expiresAt {
		return
	}
	npc.status.stunExpiresAt = time.Time{}
	s.npcs[objectID] = npc
}

func (s *Session) ApplyFear(objectID uint32, expiresAt time.Time) error {
	err := s.applyFear(objectID, expiresAt, false, false)
	if err != nil {
		return fmt.Errorf("fearApply: %w", err)
	}
	return nil
}

func (s *Session) ApplyDeathsEmbraceFear(objectID uint32, expiresAt time.Time) error {
	err := s.applyFear(objectID, expiresAt, true, false)
	if err != nil {
		return fmt.Errorf("deathsEmbraceFear: %w", err)
	}
	return nil
}

func (e *Session) ApplyFixtureFear(objectID uint32, expiresAt time.Time) error {
	err := e.applyFear(objectID, expiresAt, false, true)
	if err != nil {
		return fmt.Errorf("fixtureFear: %w", err)
	}
	return nil
}

func (e Snapshot) IsFearSpeedActive(at time.Time) bool {
	return at.Before(e.status.fearSpeedExpiresAt) && at.Before(e.status.fearExpiresAt) && !isStatusBlockedByShield(e)
}

func (e Snapshot) IsFearSpeedPublished() bool {
	return e.status.isFearSpeedPublished
}

func (s *Session) applyFear(objectID uint32, expiresAt time.Time, isDeathsEmbrace, isFixture bool) error {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return errors.New("invalid npc fear")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcFearMissing: %d", objectID)
	}
	if isStatusBlockedByShield(npc) || !isDeathsEmbrace && npc.ControlImmunity(time.Now()).Fear > 0 {
		return nil
	}
	if isFixture && npc.status.fearSpeedExpiresAt.Before(expiresAt) {
		npc.status.fearSpeedExpiresAt = expiresAt
	}
	if npc.status.fearExpiresAt.Before(expiresAt) {
		npc.status.fearExpiresAt = expiresAt
	}
	s.npcs[objectID] = npc
	return nil
}

func (s *Session) ClearFear(objectID uint32, expiresAt time.Time) {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound {
		return
	}
	if npc.status.fearSpeedExpiresAt == expiresAt {
		npc.status.fearSpeedExpiresAt = time.Time{}
	}
	if npc.status.fearExpiresAt == expiresAt {
		npc.status.fearExpiresAt = time.Time{}
	}
	s.npcs[objectID] = npc
}

func (s *Session) FearRemaining(objectID uint32, at time.Time) time.Duration {
	if s == nil || objectID == 0 || at.IsZero() {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated || isStatusBlockedByShield(npc) ||
		!at.Before(npc.status.fearExpiresAt) {
		return 0
	}
	return npc.status.fearExpiresAt.Sub(at)
}

// IsAfflicted checks only AfflictionCurse, as required by build 103 chunk 765.
func (e *Session) IsAfflicted(objectID uint32, at time.Time) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	npc, isFound := e.npcs[objectID]
	return isFound && !npc.IsDefeated && at.Before(npc.status.afflictionExpiresAt)
}

func (e *Session) TryApplyAffliction(objectID uint32, at, expiresAt time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	npc, isFound := e.npcs[objectID]
	if !isFound || npc.IsDefeated || isStatusBlockedByShield(npc) ||
		!at.Before(expiresAt) || at.Before(npc.status.afflictionExpiresAt) {
		return false
	}
	npc.status.afflictionExpiresAt = expiresAt
	e.npcs[objectID] = npc
	return true
}

func (e *Session) ClearAffliction(objectID uint32, expiresAt time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	npc, isFound := e.npcs[objectID]
	if !isFound || npc.status.afflictionExpiresAt != expiresAt {
		return
	}
	npc.status.afflictionExpiresAt = time.Time{}
	e.npcs[objectID] = npc
}

func (s *Session) ApplyCurseProfile(
	objectID uint32, expiresAt time.Time, profile CurseDamageProfile,
) error {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return errors.New("invalid npc curse")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return fmt.Errorf("npcCurseMissing: %d", objectID)
	}
	if isStatusBlockedByShield(npc) {
		return nil
	}
	if npc.status.curseExpiresAt.Before(expiresAt) {
		npc.status.curseExpiresAt = expiresAt
		npc.status.curseDamage = profile
		s.npcs[objectID] = npc
	}
	return nil
}

func (s *Session) ClearCurse(objectID uint32, expiresAt time.Time) {
	if s == nil || objectID == 0 || expiresAt.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.status.curseExpiresAt != expiresAt {
		return
	}
	npc.status.curseExpiresAt = time.Time{}
	npc.status.curseDamage = CurseDamageProfile{}
	s.npcs[objectID] = npc
}

func (s *Session) CurseRemaining(objectID uint32, at time.Time) time.Duration {
	if s == nil || objectID == 0 || at.IsZero() {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated || isStatusBlockedByShield(npc) ||
		!at.Before(npc.status.curseExpiresAt) {
		return 0
	}
	return npc.status.curseExpiresAt.Sub(at)
}

func (s *Session) HasCurseOrFear(objectID uint32, at time.Time) bool {
	if s == nil || objectID == 0 || at.IsZero() {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	npc, isFound := s.npcs[objectID]
	if !isFound || npc.IsDefeated {
		return false
	}
	return at.Before(npc.status.curseExpiresAt) || at.Before(npc.status.afflictionExpiresAt) ||
		at.Before(controlEnd(time.Time{}, npc.status.terrifyFreezes)) ||
		at.Before(npc.status.fearExpiresAt)
}

func isStatusBlockedByShield(npc Snapshot) bool {
	if time.Now().Before(npc.status.chargeProtectionEnd) {
		return true
	}
	if npc.IsTurtleActive {
		return true
	}
	return npc.IsFullyShielded()
}

// IsFullyShielded excludes directional shields that still allow hits from behind.
func (e *Snapshot) IsFullyShielded() bool {
	if !e.IsShieldActive {
		return false
	}
	_, isDirectional := NomadShielderDirectionalShieldProfile(e.Plan)
	return !isDirectional
}

func endDirectionalShield(npc *Snapshot) {
	if npc == nil || !npc.IsShieldActive {
		return
	}
	_, isDirectional := NomadShielderDirectionalShieldProfile(npc.Plan)
	if isDirectional {
		npc.IsShieldActive = false
	}
}
