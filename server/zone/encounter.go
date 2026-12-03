package zone

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/darkspinnet/darkspin/server/game"
	zoneboss "github.com/darkspinnet/darkspin/server/zone/boss"
	zonehorde "github.com/darkspinnet/darkspin/server/zone/horde"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

var ErrHordeDeferred = errors.New("horde publication deferred")

type InitialEncounterPlan struct {
	Horde          []zonenpc.SpawnPlan
	Boss           []zonenpc.SpawnPlan
	IsBossDeferred bool
}

type NamedBossPlan struct {
	NamedPublication game.CampaignDirectorNamedEventPublication
	Publication      game.CampaignDirectorPublication
	Actors           []zonenpc.SpawnPlan
}

type DeveloperBossPlan struct {
	Publication        game.CampaignDirectorPublication
	Actors             []zonenpc.SpawnPlan
	IsPositionAuthored bool
}

func (e *Zone) AssignSpawnPlanIDs(
	plans []zonenpc.SpawnPlan,
) ([]zonenpc.SpawnPlan, error) {
	if len(plans) == 0 {
		return plans, nil
	}
	if e == nil {
		return nil, errors.New("spawn plan zone unavailable")
	}
	e.mu.RLock()
	state := e.state
	objectID := e.info.ObjectID
	e.mu.RUnlock()
	if state != StateActive || objectID == nil {
		return nil, errors.New("spawn plan allocator unavailable")
	}
	firstObjectID, err := objectID.Reserve(uint32(len(plans)))
	if err != nil {
		return nil, fmt.Errorf("spawnPlanReserve: %w", err)
	}
	assigned := append([]zonenpc.SpawnPlan(nil), plans...)
	for index := range assigned {
		assigned[index].ObjectID = firstObjectID + uint32(index)
	}
	return e.info.NPCs.PrepareAffixPlans(assigned), nil
}

func (e *Zone) PlanInitialEncounter(
	publication game.CampaignDirectorPublication,
	gameID uint32, chainLevelIndex uint32,
) (InitialEncounterPlan, error) {
	if e == nil {
		return InitialEncounterPlan{}, errors.New("encounter planning zone unavailable")
	}
	e.mu.RLock()
	directorDefinition := e.info.DirectorDefinition
	objectID := e.info.ObjectID
	horde := e.info.Horde
	population := e.info.Population
	e.mu.RUnlock()
	if objectID == nil {
		return InitialEncounterPlan{}, errors.New("encounter planning allocator unavailable")
	}
	hordePlans, nextHordeObjectID, err := zonehorde.PlanFirstWaveWithPolicy(
		directorDefinition, publication, objectID.Next(), gameID, population.SectionRosters(), horde.EncounterPolicy(publication),
	)
	if err != nil {
		return InitialEncounterPlan{}, fmt.Errorf("initialHordePlan: %w", err)
	}
	if len(hordePlans) != 0 && nextHordeObjectID <= hordePlans[0].ObjectID {
		return InitialEncounterPlan{}, errors.New("initial horde object range invalid")
	}
	hordePlans, err = e.AssignSpawnPlanIDs(hordePlans)
	if err != nil {
		return InitialEncounterPlan{}, fmt.Errorf("initialHordeID: %w", err)
	}
	if len(hordePlans) != 0 {
		return InitialEncounterPlan{Horde: hordePlans}, nil
	}
	bossPlans, _, err := zoneboss.PlanInitialEncounter(
		directorDefinition, publication, objectID.Next(), gameID, chainLevelIndex,
	)
	if err != nil {
		return InitialEncounterPlan{}, fmt.Errorf("initialBossPlan: %w", err)
	}
	if len(bossPlans) != 0 && bossPlans[0].IsCaptain {
		if horde == nil {
			return InitialEncounterPlan{}, errors.New("initial boss order unavailable")
		}
		err = zoneboss.ValidateInitialOrder(horde)
		if errors.Is(err, zoneboss.ErrHordeActive) {
			return InitialEncounterPlan{
				Boss: bossPlans, IsBossDeferred: true,
			}, nil
		}
		if err != nil {
			return InitialEncounterPlan{}, fmt.Errorf("initialBossOrder: %w", err)
		}
	}
	bossPlans, err = e.AssignSpawnPlanIDs(bossPlans)
	if err != nil {
		return InitialEncounterPlan{}, fmt.Errorf("initialBossID: %w", err)
	}
	return InitialEncounterPlan{Boss: bossPlans}, nil
}

func (e *Zone) PlanHordeFollowup(
	transition zonehorde.Transition,
	targetObjectID uint32,
	gameID uint32,
) ([]zonenpc.SpawnPlan, error) {
	if e == nil || targetObjectID == 0 || transition.NextWaveActorCount == 0 {
		return nil, errors.New("horde followup planning invalid")
	}
	e.mu.RLock()
	directorDefinition := e.info.DirectorDefinition
	objectID := e.info.ObjectID
	horde := e.info.Horde
	npc := e.info.NPCs
	population := e.info.Population
	e.mu.RUnlock()
	if objectID == nil || horde == nil || npc == nil {
		return nil, errors.New("horde followup authority unavailable")
	}
	publication, isFound := horde.Publication(transition.MarkerSetName)
	if !isFound {
		return nil, errors.New("horde followup publication missing")
	}
	plans, nextHordeObjectID, err := zonehorde.PlanWaveWithPolicy(
		directorDefinition, publication, objectID.Next(), gameID,
		transition.NextWaveActorCount, transition.NextWaveOrdinal, population.SectionRosters(), horde.EncounterPolicy(publication),
	)
	if err != nil {
		return nil, fmt.Errorf("hordeFollowupPlan: %w", err)
	}
	if len(plans) != 0 && nextHordeObjectID <= plans[0].ObjectID {
		return nil, errors.New("horde followup object range invalid")
	}
	plans, err = e.AssignSpawnPlanIDs(plans)
	if err != nil {
		return nil, fmt.Errorf("hordeFollowupID: %w", err)
	}
	err = npc.CanAdd(plans, targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("hordeFollowupNPC: %w", err)
	}
	err = horde.CanAdmitNextWave(transition.MarkerSetName, plans)
	if err != nil {
		return nil, fmt.Errorf("hordeFollowupState: %w", err)
	}
	return plans, nil
}

func (e *Zone) PlanBossFollowup(
	targetObjectID uint32,
	gameID uint32,
	actorCount int,
) ([]zonenpc.SpawnPlan, error) {
	if e == nil || targetObjectID == 0 || actorCount <= 0 {
		return nil, errors.New("boss followup planning invalid")
	}
	e.mu.RLock()
	directorDefinition := e.info.DirectorDefinition
	objectID := e.info.ObjectID
	boss := e.info.Boss
	npc := e.info.NPCs
	e.mu.RUnlock()
	if objectID == nil || boss == nil || npc == nil {
		return nil, errors.New("boss followup authority unavailable")
	}
	leaderPlan, isLeaderFound := boss.LeaderPlan()
	if !isLeaderFound {
		return nil, errors.New("boss followup leader missing")
	}
	if actorCount == 1 {
		plans := []zonenpc.SpawnPlan{leaderPlan}
		err := npc.CanAdd(plans, targetObjectID)
		if err != nil {
			return nil, fmt.Errorf("bossFollowupNPC: %w", err)
		}
		err = boss.CanAdmitSecondWave(plans)
		if err != nil {
			return nil, fmt.Errorf("bossFollowupState: %w", err)
		}
		return plans, nil
	}
	if actorCount != 1+int(directorDefinition.BossSpawnRules.Resolved().InitialBossAddCount) {
		return nil, errors.New("boss followup actor count unsupported")
	}
	publication, isFound := boss.Publication()
	if !isFound {
		return nil, errors.New("boss followup publication missing")
	}
	addPlans, _, err := zoneboss.PlanInitialSecondWave(
		directorDefinition, publication, objectID.Next(), gameID,
	)
	if err != nil {
		return nil, fmt.Errorf("bossFollowupPlan: %w", err)
	}
	addPlans, err = e.AssignSpawnPlanIDs(addPlans)
	if err != nil {
		return nil, fmt.Errorf("bossFollowupID: %w", err)
	}
	plans := append([]zonenpc.SpawnPlan{leaderPlan}, addPlans...)
	err = npc.CanAdd(plans, targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("bossFollowupNPC: %w", err)
	}
	err = boss.CanAdmitSecondWave(plans)
	if err != nil {
		return nil, fmt.Errorf("bossFollowupState: %w", err)
	}
	return plans, nil
}

func (e *Zone) PlanDeveloperBoss(
	level string,
	gameID uint32,
	chainLevelIndex uint32,
) (DeveloperBossPlan, error) {
	if e == nil {
		return DeveloperBossPlan{}, errors.New("developer boss zone unavailable")
	}
	e.mu.RLock()
	directorDefinition := e.info.DirectorDefinition
	objectID := e.info.ObjectID
	e.mu.RUnlock()
	if objectID == nil {
		return DeveloperBossPlan{}, errors.New("developer boss allocator unavailable")
	}
	publication := game.CampaignDirectorPublication{}
	plans := make([]zonenpc.SpawnPlan, 0)
	isPositionAuthored := false
	var err error
	if strings.EqualFold(level, game.InitialChainLevel) ||
		strings.EqualFold(directorDefinition.Level, game.InitialChainLevel) {
		publication, err = zoneboss.InitialDeveloperPublication(
			directorDefinition,
		)
		if err == nil {
			plans, _, err = zoneboss.PlanInitialEncounter(
				directorDefinition, publication, objectID.Next(), gameID,
				chainLevelIndex,
			)
		}
	} else {
		namedPublication, publicationErr := zoneboss.DeveloperPublication(
			directorDefinition,
		)
		if publicationErr != nil {
			return DeveloperBossPlan{},
				fmt.Errorf("developerBossPublication: %w", publicationErr)
		}
		publication, plans, _, err = zoneboss.PlanNamedEncounter(
			directorDefinition, namedPublication, objectID.Next(),
			gameID, chainLevelIndex,
		)
		isPositionAuthored = true
	}
	if err != nil {
		return DeveloperBossPlan{}, fmt.Errorf("developerBossPlan: %w", err)
	}
	plans, err = e.AssignSpawnPlanIDs(plans)
	if err != nil {
		return DeveloperBossPlan{}, fmt.Errorf("developerBossID: %w", err)
	}
	if len(plans) == 0 {
		return DeveloperBossPlan{}, errors.New("developer boss plan empty")
	}
	return DeveloperBossPlan{
		Publication:        publication,
		Actors:             plans,
		IsPositionAuthored: isPositionAuthored,
	}, nil
}

func (e *Zone) AdmitDeveloperBoss(publication game.CampaignDirectorPublication, targetObjectID uint32, plans []zonenpc.SpawnPlan) error {
	plans, err := e.AdmitDeveloperBossPlans(publication, targetObjectID, plans)
	if err != nil {
		return fmt.Errorf("developerBossAdmit: %w", err)
	}
	return nil
}

func (e *Zone) AdmitDeveloperBossPlans(
	publication game.CampaignDirectorPublication,
	targetObjectID uint32,
	plans []zonenpc.SpawnPlan,
) ([]zonenpc.SpawnPlan, error) {
	if e == nil {
		return nil, errors.New("developer boss zone unavailable")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state != StateActive || targetObjectID == 0 || len(plans) == 0 {
		return nil, errors.New("developer boss admission invalid")
	}
	if e.info.NPCs == nil || e.info.Boss == nil {
		return nil, errors.New("developer boss authority unavailable")
	}
	err := e.info.Boss.CanArm(publication, plans)
	if err == nil {
		err = e.info.NPCs.CanAdd(plans, targetObjectID)
	}
	if err != nil {
		return nil, fmt.Errorf("developerBossCheck: %w", err)
	}
	plans, err = e.info.NPCs.Admit(plans, targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("developerBossNPCAdd: %w", err)
	}
	err = e.info.Boss.Arm(publication, plans)
	if err == nil {
		err = e.info.Boss.Admit(plans)
	}
	if err != nil {
		rollbackErr := e.info.NPCs.RollbackAdd(plans)
		return nil, fmt.Errorf(
			"developerBossCommit: %w", errors.Join(err, rollbackErr),
		)
	}
	return plans, nil
}

// ArmBossEncounter commits an authored director publication and reserves its
// boss plans. AdmitBoss publishes the captain's delayed opening phase or the
// Destructor itself without a pre-wave.
func (e *Zone) ArmBossEncounter(
	publication game.CampaignDirectorPublication,
	targetObjectID uint32,
	plans []zonenpc.SpawnPlan,
) error {
	if e == nil {
		return errors.New("boss encounter zone unavailable")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state != StateActive || targetObjectID == 0 || len(plans) == 0 {
		return errors.New("boss encounter admission invalid")
	}
	if plans[0].IsCaptain {
		err := zoneboss.ValidateInitialOrder(e.info.Horde)
		if err != nil {
			return fmt.Errorf("bossOrder: %w", err)
		}
	}
	if e.info.Director == nil || e.info.Boss == nil || e.info.NPCs == nil {
		return errors.New("boss encounter authority unavailable")
	}
	err := e.info.Director.CanAccept(publication)
	if err != nil {
		return fmt.Errorf("bossPublicationCheck: %w", err)
	}
	err = e.info.Boss.CanArm(publication, plans)
	if err != nil {
		return fmt.Errorf("bossStateCheck: %w", err)
	}
	livePlans := plans
	if plans[0].IsCaptain && len(plans) > 1 {
		livePlans = plans[1:]
	}
	err = e.info.NPCs.CanAdd(livePlans, targetObjectID)
	if err != nil {
		return fmt.Errorf("bossNPCCheck: %w", err)
	}
	err = e.info.Director.Accept(publication)
	if err != nil {
		return fmt.Errorf("bossPublicationAccept: %w", err)
	}
	err = e.info.Boss.Arm(publication, plans)
	if err != nil {
		return fmt.Errorf("bossStateArm: %w", err)
	}
	return nil
}

// AdmitFirstHorde commits the director publication, live NPCs, and horde
// state under one zone lock. Later authored triggers remain pending while an
// earlier horde owns the route.
func (e *Zone) AdmitFirstHorde(publication game.CampaignDirectorPublication, targetObjectID uint32, plans []zonenpc.SpawnPlan) error {
	plans, err := e.AdmitFirstHordePlans(publication, targetObjectID, plans)
	if err != nil {
		return fmt.Errorf("firstHordeAdmit: %w", err)
	}
	return nil
}

func (e *Zone) AdmitFirstHordePlans(
	publication game.CampaignDirectorPublication,
	targetObjectID uint32,
	plans []zonenpc.SpawnPlan,
) ([]zonenpc.SpawnPlan, error) {
	if e == nil {
		return nil, errors.New("horde encounter zone unavailable")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state != StateActive || targetObjectID == 0 || len(plans) == 0 {
		return nil, errors.New("horde encounter admission invalid")
	}
	if e.info.Director == nil || e.info.Horde == nil || e.info.NPCs == nil {
		return nil, errors.New("horde encounter authority unavailable")
	}
	err := zonehorde.ValidateInitialOrder(publication, e.info.Horde)
	if err != nil {
		if zonehorde.IsInitialDeferred(publication, e.info.Horde) {
			return nil, ErrHordeDeferred
		}
		return nil, fmt.Errorf("hordeOrder: %w", err)
	}
	err = e.info.Director.CanAccept(publication)
	if err != nil {
		return nil, fmt.Errorf("hordePublicationCheck: %w", err)
	}
	err = e.info.NPCs.CanAdd(plans, targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("hordeNPCCheck: %w", err)
	}
	err = e.info.Horde.CanAdmitFirstWave(publication, plans)
	if err != nil {
		return nil, fmt.Errorf("hordeStateCheck: %w", err)
	}
	plans, err = e.info.NPCs.Admit(plans, targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("hordeNPCAdd: %w", err)
	}
	err = e.info.Director.Accept(publication)
	if err != nil {
		rollbackErr := e.info.NPCs.RollbackAdd(plans)
		return nil, fmt.Errorf(
			"hordePublicationAccept: %w", errors.Join(err, rollbackErr),
		)
	}
	err = e.info.Horde.AdmitFirstWave(publication, plans)
	if err != nil {
		rollbackErr := e.info.NPCs.RollbackAdd(plans)
		return nil, fmt.Errorf(
			"hordeStateAdmit: %w", errors.Join(err, rollbackErr),
		)
	}
	return plans, nil
}

func (e *Zone) CanAdmitBossAfterHorde(
	completion zonehorde.Completion,
) bool {
	if e == nil {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.state == StateActive &&
		e.info.Director != nil &&
		e.info.NPCs != nil &&
		e.info.Boss != nil &&
		e.info.Boss.IsDormant() &&
		zoneboss.IsFinalAuthoredHordeCompletion(
			e.info.DirectorDefinition, completion,
		)
}

func (e *Zone) PlanBossAfterHorde(
	completion zonehorde.Completion,
	gameID uint32,
	chainLevelIndex uint32,
) (NamedBossPlan, bool, error) {
	if !e.CanAdmitBossAfterHorde(completion) {
		return NamedBossPlan{}, false, nil
	}
	e.mu.RLock()
	directorDefinition := e.info.DirectorDefinition
	objectID := e.info.ObjectID
	e.mu.RUnlock()
	if objectID == nil {
		return NamedBossPlan{}, false,
			errors.New("named boss allocator unavailable")
	}
	bossIdentity, err := zoneboss.DeveloperPublication(directorDefinition)
	if err != nil {
		return NamedBossPlan{}, false, fmt.Errorf("namedBossIdentity: %w", err)
	}
	namedPublication, err := e.prepareNamedEvent(
		bossIdentity.MarkerSetOrdinal,
		completion.TriggerMarkerID,
		bossIdentity.EventName,
	)
	if err != nil {
		return NamedBossPlan{}, false, fmt.Errorf("namedBossPrepare: %w", err)
	}
	publication, plans, _, err := zoneboss.PlanNamedEncounter(
		directorDefinition, namedPublication, objectID.Next(),
		gameID, chainLevelIndex,
	)
	if err != nil {
		return NamedBossPlan{}, false, fmt.Errorf("namedBossPlan: %w", err)
	}
	plans, err = e.AssignSpawnPlanIDs(plans)
	if err != nil {
		return NamedBossPlan{}, false, fmt.Errorf("namedBossID: %w", err)
	}
	return NamedBossPlan{
		NamedPublication: namedPublication,
		Publication:      publication,
		Actors:           plans,
	}, true, nil
}

// PlanBossNearPosition resolves a dormant server boss listener at its authored
// arena. Build 103 exposes client and server halves of the listener graph, but
// the client callback is transient and cannot itself admit the server-owned
// boss, so proximity remains the conservative recovery authority.
func (e *Zone) PlanBossNearPosition(
	position game.Vec3, gameID uint32, chainLevelIndex uint32,
) (NamedBossPlan, bool, error) {
	if e == nil || !isFiniteEncounterPosition(position) {
		return NamedBossPlan{}, false, nil
	}
	e.mu.RLock()
	isAvailable := e.state == StateActive && e.info.Director != nil &&
		e.info.NPCs != nil && e.info.Boss != nil && e.info.Boss.IsDormant() &&
		!strings.EqualFold(e.info.DirectorDefinition.Level, game.InitialChainLevel)
	directorDefinition := e.info.DirectorDefinition
	objectID := e.info.ObjectID
	e.mu.RUnlock()
	if !isAvailable || objectID == nil {
		return NamedBossPlan{}, false, nil
	}
	for _, markerSet := range directorDefinition.MarkerSets {
		for _, trigger := range markerSet.Triggers {
			if trigger.SpawnTrigger == nil || trigger.SpawnTrigger.TriggerVolume == nil {
				continue
			}
			for _, event := range trigger.Events {
				if zoneboss.IsNamedCallback(event.CallbackName) && event.TriggerRadius > 0 {
					// Proximity recovery must not bypass authored party/dwell gates.
					return NamedBossPlan{}, false, nil
				}
			}
		}
	}
	bossIdentity, err := zoneboss.DeveloperPublicationNearPosition(
		directorDefinition, position, zoneboss.NamedBossArenaRadius,
	)
	if err != nil {
		if errors.Is(err, zoneboss.ErrNoNamedBossNearby) {
			return NamedBossPlan{}, false, nil
		}
		return NamedBossPlan{}, false, fmt.Errorf("nearBossLookup: %w", err)
	}
	anchor, isAnchorFound := namedBossAnchor(bossIdentity)
	if !isAnchorFound {
		return NamedBossPlan{}, false, fmt.Errorf(
			"nearBossAnchor: level %q marker_set=%q event=%q source=%d missing boss listener",
			directorDefinition.Level, bossIdentity.MarkerSetName,
			bossIdentity.EventName, bossIdentity.SourceObjectID,
		)
	}
	namedPublication, err := e.prepareNamedEvent(
		bossIdentity.MarkerSetOrdinal, bossIdentity.SourceObjectID,
		bossIdentity.EventName,
	)
	if err != nil {
		return NamedBossPlan{}, false, fmt.Errorf("nearBossPrepare: %w", err)
	}
	publication, plans, _, err := zoneboss.PlanNamedEncounter(
		directorDefinition, namedPublication, objectID.Next(), gameID,
		chainLevelIndex,
	)
	if err != nil {
		return NamedBossPlan{}, false, fmt.Errorf("nearBossPlan: %w", err)
	}
	if publication.TriggerMarkerID != anchor.MarkerID {
		return NamedBossPlan{}, false, fmt.Errorf(
			"nearBossIdentity: source=%d anchor=%d planned=%d",
			bossIdentity.SourceObjectID, anchor.MarkerID,
			publication.TriggerMarkerID,
		)
	}
	plans, err = e.AssignSpawnPlanIDs(plans)
	if err != nil {
		return NamedBossPlan{}, false, fmt.Errorf("nearBossID: %w", err)
	}
	return NamedBossPlan{
		NamedPublication: namedPublication,
		Publication:      publication,
		Actors:           plans,
	}, true, nil
}

// PlanBossFromTrigger resolves the selected authored trigger through its live
// named-event listeners. The trigger publication remains pending until the
// encounter has been admitted.
func (e *Zone) PlanBossFromTrigger(
	trigger game.CampaignDirectorPublication, gameID uint32,
	chainLevelIndex uint32,
) (NamedBossPlan, error) {
	if e == nil || !zoneboss.IsNamedCallback(trigger.CallbackName) ||
		trigger.TriggerMarkerID == 0 || trigger.EventName == "" {
		return NamedBossPlan{}, errors.New("named boss trigger invalid")
	}
	e.mu.RLock()
	directorDefinition := e.info.DirectorDefinition
	objectID := e.info.ObjectID
	isAvailable := e.state == StateActive && e.info.Boss != nil &&
		e.info.Boss.IsDormant()
	e.mu.RUnlock()
	if !isAvailable || objectID == nil {
		return NamedBossPlan{}, errors.New("named boss trigger unavailable")
	}
	namedPublication, err := e.prepareNamedEvent(
		trigger.MarkerSetOrdinal, trigger.TriggerMarkerID, trigger.EventName,
	)
	if err != nil {
		return NamedBossPlan{}, fmt.Errorf("triggerBossPrepare: %w", err)
	}
	publication, plans, _, err := zoneboss.PlanNamedEncounter(
		directorDefinition, namedPublication, objectID.Next(), gameID,
		chainLevelIndex,
	)
	if err != nil {
		return NamedBossPlan{}, fmt.Errorf("triggerBossPlan: %w", err)
	}
	plans, err = e.AssignSpawnPlanIDs(plans)
	if err != nil {
		return NamedBossPlan{}, fmt.Errorf("triggerBossID: %w", err)
	}
	return NamedBossPlan{
		NamedPublication: namedPublication, Publication: publication,
		Actors: plans,
	}, nil
}

// IsStandaloneBossEncounter reports whether the active chain occurrence uses
// a zone boss rather than a captain promoted into the boss encounter.
func (e *Zone) IsStandaloneBossEncounter(chainLevelIndex uint32) bool {
	if e == nil || chainLevelIndex == 0 {
		return false
	}
	e.mu.RLock()
	director := e.info.DirectorDefinition
	e.mu.RUnlock()
	nounName, isFound := zoneboss.NamedBossNounForDirector(director, chainLevelIndex)
	return isFound && zoneboss.IsFinalBossNoun(nounName)
}

func namedBossAnchor(
	publication game.CampaignDirectorNamedEventPublication,
) (game.CampaignDirectorListenerPublication, bool) {
	for _, listener := range publication.Listeners {
		if zoneboss.IsNamedCallback(listener.CallbackName) &&
			strings.EqualFold(listener.NounName, "SpawnPoint_DirectorBoss.Noun") {
			return listener, true
		}
	}
	return game.CampaignDirectorListenerPublication{}, false
}

func isFiniteEncounterPosition(position game.Vec3) bool {
	return !math.IsNaN(float64(position.X)) &&
		!math.IsNaN(float64(position.Y)) &&
		!math.IsNaN(float64(position.Z)) &&
		!math.IsInf(float64(position.X), 0) &&
		!math.IsInf(float64(position.Y), 0) &&
		!math.IsInf(float64(position.Z), 0)
}

// AdmitNamedBossEncounter atomically validates the candidate boss state and
// commits its named director event and NPC population to this zone.
func (e *Zone) AdmitNamedBossEncounter(
	namedPublication game.CampaignDirectorNamedEventPublication,
	publication game.CampaignDirectorPublication,
	targetObjectID uint32,
	plans []zonenpc.SpawnPlan,
) error {
	plans, err := e.AdmitNamedBossPlans(namedPublication, publication, targetObjectID, plans)
	if err != nil {
		return fmt.Errorf("namedBossAdmit: %w", err)
	}
	return nil
}

func (e *Zone) AdmitNamedBossPlans(namedPublication game.CampaignDirectorNamedEventPublication, publication game.CampaignDirectorPublication, targetObjectID uint32, plans []zonenpc.SpawnPlan) ([]zonenpc.SpawnPlan, error) {
	plans, err := e.admitNamedBossEncounter(
		namedPublication, publication, game.CampaignDirectorPublication{},
		targetObjectID, plans,
	)
	if err != nil {
		return nil, fmt.Errorf("namedPlans: %w", err)
	}
	return plans, nil
}

func (e *Zone) AdmitTriggeredNamedBossEncounter(
	namedPublication game.CampaignDirectorNamedEventPublication,
	publication game.CampaignDirectorPublication,
	trigger game.CampaignDirectorPublication,
	targetObjectID uint32, plans []zonenpc.SpawnPlan,
) error {
	plans, err := e.AdmitTriggeredNamedBossPlans(namedPublication, publication, trigger, targetObjectID, plans)
	if err != nil {
		return fmt.Errorf("triggeredBossAdmit: %w", err)
	}
	return nil
}

func (e *Zone) AdmitTriggeredNamedBossPlans(namedPublication game.CampaignDirectorNamedEventPublication, publication game.CampaignDirectorPublication, trigger game.CampaignDirectorPublication, targetObjectID uint32, plans []zonenpc.SpawnPlan) ([]zonenpc.SpawnPlan, error) {
	if trigger.TriggerMarkerID == 0 || !zoneboss.IsNamedCallback(trigger.CallbackName) {
		return nil, errors.New("named boss trigger invalid")
	}
	plans, err := e.admitNamedBossEncounter(
		namedPublication, publication, trigger, targetObjectID, plans,
	)
	if err != nil {
		return nil, fmt.Errorf("triggeredPlans: %w", err)
	}
	return plans, nil
}

func (e *Zone) admitNamedBossEncounter(
	namedPublication game.CampaignDirectorNamedEventPublication,
	publication game.CampaignDirectorPublication,
	trigger game.CampaignDirectorPublication,
	targetObjectID uint32, plans []zonenpc.SpawnPlan,
) ([]zonenpc.SpawnPlan, error) {
	if e == nil {
		return nil, errors.New("named boss zone unavailable")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state != StateActive || targetObjectID == 0 || len(plans) == 0 {
		return nil, errors.New("named boss admission invalid")
	}
	if e.info.Director == nil || e.info.NPCs == nil || e.info.Boss == nil {
		return nil, errors.New("named boss authority unavailable")
	}
	// Plans may wait for tutorial activation while another admission completes.
	// Validate the live encounter under the zone lock before adding actors or
	// accepting events; a fresh candidate alone always appears dormant.
	err := e.info.Boss.CanArm(publication, plans)
	if err != nil {
		return nil, fmt.Errorf("namedBossState: %w", err)
	}
	candidateBoss := zoneboss.NewSession()
	err = candidateBoss.Arm(publication, plans)
	if err == nil {
		err = candidateBoss.Admit(plans)
	}
	livePlans := plans
	if err == nil && candidateBoss.IsLeaderDeferred() {
		livePlans = plans[1:]
	}
	if err == nil {
		err = e.info.NPCs.CanAdd(livePlans, targetObjectID)
	}
	if err == nil {
		err = e.info.Director.CanAcceptNamedEvent(namedPublication)
	}
	if err == nil && trigger.TriggerMarkerID != 0 {
		err = e.info.Director.CanAccept(trigger)
	}
	if err != nil {
		return nil, fmt.Errorf("namedBossCheck: %w", err)
	}
	livePlans, err = e.info.NPCs.Admit(livePlans, targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("namedBossNPCAdd: %w", err)
	}
	canonicalPlans := append([]zonenpc.SpawnPlan(nil), plans...)
	copy(canonicalPlans[len(plans)-len(livePlans):], livePlans)
	plans = canonicalPlans
	candidateBoss = zoneboss.NewSession()
	err = candidateBoss.Arm(publication, plans)
	if err == nil {
		err = candidateBoss.Admit(plans)
	}
	if err != nil {
		rollbackErr := e.info.NPCs.RollbackAdd(livePlans)
		return nil, fmt.Errorf("namedBossCanonical: %w", errors.Join(err, rollbackErr))
	}
	playerCount := max(uint32(1), uint32(len(e.members)))
	err = e.info.NPCs.ConfigureShieldedAffix(
		livePlans, e.info.Difficulty, playerCount,
	)
	if err != nil {
		rollbackErr := e.info.NPCs.RollbackAdd(livePlans)
		return nil, fmt.Errorf(
			"namedBossShield: %w", errors.Join(err, rollbackErr),
		)
	}
	err = e.info.NPCs.ConfigureCarapaceAffix(livePlans, e.info.Difficulty)
	if err != nil {
		rollbackErr := e.info.NPCs.RollbackAdd(livePlans)
		return nil, fmt.Errorf(
			"namedBossCarapace: %w", errors.Join(err, rollbackErr),
		)
	}
	err = e.info.Director.AcceptNamedEvent(namedPublication)
	if err != nil {
		rollbackErr := e.info.NPCs.RollbackAdd(livePlans)
		return nil, fmt.Errorf(
			"namedBossPublication: %w", errors.Join(err, rollbackErr),
		)
	}
	if trigger.TriggerMarkerID != 0 {
		err = e.info.Director.Accept(trigger)
		if err != nil {
			rollbackErr := e.info.NPCs.RollbackAdd(livePlans)
			return nil, fmt.Errorf("namedBossTrigger: %w", errors.Join(err, rollbackErr))
		}
	}
	err = e.info.Boss.Replace(candidateBoss)
	if err != nil {
		rollbackErr := e.info.NPCs.RollbackAdd(livePlans)
		return nil, fmt.Errorf(
			"namedBossReplace: %w", errors.Join(err, rollbackErr),
		)
	}
	return plans, nil
}
