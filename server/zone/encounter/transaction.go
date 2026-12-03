package encounter

import (
	"errors"
	"fmt"
	"slices"

	zoneboss "github.com/darkspinnet/darkspin/server/zone/boss"
	zonehorde "github.com/darkspinnet/darkspin/server/zone/horde"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type DamageTransition struct {
	Horde zonehorde.Transition
	Boss  zoneboss.Transition
}

func ObserveDamage(
	hordeSession *zonehorde.Session,
	bossSession *zoneboss.Session,
	result zonenpc.DamageResult,
) (DamageTransition, error) {
	if result.ObjectID == 0 {
		return DamageTransition{}, errors.New("damage observation invalid")
	}
	transition := DamageTransition{}
	if result.IsDefeated && hordeSession != nil {
		hordeTransition, err := hordeSession.Defeat(result)
		if err != nil {
			return DamageTransition{}, fmt.Errorf("damageHorde: %w", err)
		}
		transition.Horde = hordeTransition
	}
	if bossSession == nil {
		return transition, nil
	}
	bossTransition, err := bossSession.ObserveDamage(result)
	if err != nil {
		return DamageTransition{}, fmt.Errorf("damageBoss: %w", err)
	}
	transition.Boss = bossTransition
	return transition, nil
}

func AdmitHordeWave(
	npcSession *zonenpc.Session, hordeSession *zonehorde.Session,
	targetObjectID uint32, markerSetName string, plans []zonenpc.SpawnPlan,
) error {
	plans, err := AdmitHordeWavePlans(npcSession, hordeSession, targetObjectID, markerSetName, plans)
	if err != nil {
		return fmt.Errorf("hordePlans: %w", err)
	}
	return nil
}

func AdmitHordeWavePlans(
	npcSession *zonenpc.Session,
	hordeSession *zonehorde.Session,
	targetObjectID uint32, markerSetName string,
	plans []zonenpc.SpawnPlan,
) ([]zonenpc.SpawnPlan, error) {
	if npcSession == nil || hordeSession == nil ||
		targetObjectID == 0 || markerSetName == "" || len(plans) == 0 {
		return nil, errors.New("horde admission invalid")
	}
	err := npcSession.CanAdd(plans, targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("hordeNPCCheck: %w", err)
	}
	err = hordeSession.CanAdmitNextWave(markerSetName, plans)
	if err != nil {
		return nil, fmt.Errorf("hordeStateCheck: %w", err)
	}
	plans, err = npcSession.Admit(plans, targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("hordeNPCAdd: %w", err)
	}
	err = hordeSession.AdmitNextWave(markerSetName, plans)
	if err != nil {
		rollbackErr := npcSession.RollbackAdd(plans)
		return nil, fmt.Errorf(
			"hordeStateAdmit: %w", errors.Join(err, rollbackErr),
		)
	}
	return plans, nil
}

func AdmitBossSecondWave(
	npcSession *zonenpc.Session, bossSession *zoneboss.Session,
	targetObjectID uint32, plans []zonenpc.SpawnPlan, difficulty, playerCount uint32,
) error {
	plans, err := AdmitBossSecondWavePlans(npcSession, bossSession, targetObjectID, plans, difficulty, playerCount)
	if err != nil {
		return fmt.Errorf("secondWavePlans: %w", err)
	}
	return nil
}

func AdmitBossSecondWavePlans(
	npcSession *zonenpc.Session,
	bossSession *zoneboss.Session,
	targetObjectID uint32, plans []zonenpc.SpawnPlan,
	difficulty uint32, playerCount uint32,
) ([]zonenpc.SpawnPlan, error) {
	if npcSession == nil || bossSession == nil ||
		targetObjectID == 0 || len(plans) == 0 || difficulty == 0 ||
		playerCount == 0 {
		return nil, errors.New("boss admission invalid")
	}
	err := npcSession.CanAdd(plans, targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("bossNPCCheck: %w", err)
	}
	err = bossSession.CanAdmitSecondWave(plans)
	if err != nil {
		return nil, fmt.Errorf("bossStateCheck: %w", err)
	}
	admittedPlans, err := npcSession.Admit(plans, targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("bossNPCAdd: %w", err)
	}
	err = npcSession.ConfigureShieldedAffix(admittedPlans, difficulty, playerCount)
	if err != nil {
		rollbackErr := npcSession.RollbackAdd(admittedPlans)
		return nil, fmt.Errorf(
			"bossShield: %w", errors.Join(err, rollbackErr),
		)
	}
	err = npcSession.ConfigureCarapaceAffix(admittedPlans, difficulty)
	if err != nil {
		rollbackErr := npcSession.RollbackAdd(admittedPlans)
		return nil, fmt.Errorf(
			"bossCarapace: %w", errors.Join(err, rollbackErr),
		)
	}
	err = bossSession.AdmitSecondWavePlans(plans, admittedPlans)
	if err != nil {
		rollbackErr := npcSession.RollbackAdd(admittedPlans)
		return nil, fmt.Errorf(
			"bossStateAdmit: %w", errors.Join(err, rollbackErr),
		)
	}
	return admittedPlans, nil
}

// AdmitBoss admits a Destructor immediately. A deferred captain stays dormant
// while its opening adds enter the live NPC session.
func AdmitBoss(
	npcSession *zonenpc.Session, bossSession *zoneboss.Session,
	targetObjectID uint32, plans []zonenpc.SpawnPlan,
) error {
	plans, err := AdmitBossPlans(npcSession, bossSession, targetObjectID, plans)
	if err != nil {
		return fmt.Errorf("bossPlans: %w", err)
	}
	return nil
}

func AdmitBossPlans(
	npcSession *zonenpc.Session,
	bossSession *zoneboss.Session,
	targetObjectID uint32,
	plans []zonenpc.SpawnPlan,
) ([]zonenpc.SpawnPlan, error) {
	if npcSession == nil || bossSession == nil ||
		targetObjectID == 0 || len(plans) == 0 {
		return nil, errors.New("boss admission invalid")
	}
	addPlans := plans[1:]
	if !bossSession.IsLeaderDeferred() {
		addPlans = plans
	}
	err := npcSession.CanAdd(addPlans, targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("bossNPCCheck: %w", err)
	}
	err = bossSession.CanAdmit(plans)
	if err != nil {
		return nil, fmt.Errorf("bossStateCheck: %w", err)
	}
	admittedPlans, err := npcSession.Admit(addPlans, targetObjectID)
	if err != nil {
		return nil, fmt.Errorf("bossNPCAdd: %w", err)
	}
	canonicalPlans := admittedPlans
	if len(addPlans) != len(plans) {
		canonicalPlans = slices.Clone(plans)
		canonicalPlans[0] = plans[0].Clone()
		copy(canonicalPlans[1:], admittedPlans)
	}
	err = bossSession.AdmitPlans(plans, canonicalPlans)
	if err != nil {
		rollbackErr := npcSession.RollbackAdd(admittedPlans)
		return nil, fmt.Errorf(
			"bossStateAdmit: %w", errors.Join(err, rollbackErr),
		)
	}
	return canonicalPlans, nil
}
