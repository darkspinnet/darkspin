package gameplay

import (
	"slices"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
)

const voodooCharmPollInterval = 100 * time.Millisecond

type voodooActorKey struct {
	zone          *zone.Zone
	member        gameplayMemberKey
	generation    uint64
	objectID      uint32
	creatureIndex uint32
}

type voodooActor struct {
	key           voodooActorKey
	position      game.Vec3
	footprint     *game.NavigationFootprint
	member        gameplayPeerSession
	hitPoint      float32
	deathRevision uint64
	isCompanion   bool
}

func (e *voodooActor) isAlly(target *voodooActor) bool {
	if e.key.zone != target.key.zone || e.key.member.gameID != target.key.member.gameID ||
		e.member.binding.Mode != target.member.binding.Mode {
		return false
	}
	// Campaign bots have team 1 even when human players have no assigned team.
	return e.member.binding.Mode == game.ModeChain || e.member.binding.Team == target.member.binding.Team
}

type voodooCharmProvider struct {
	isOverdrive   bool
	radius        float32
	charm         voodooCharmReturn
	contacts      map[voodooActorKey]bool
	deathRevision uint64
}

// Each provider remembers rejected requests too. A rejected UniqueIrreplaceable
// request returns GUID zero, which AuraUtils retains until that actor exits.
type voodooCharmWorld struct {
	providers    map[voodooActorKey]*voodooCharmProvider
	owners       map[voodooActorKey]voodooActorKey
	deaths       map[voodooActorKey]uint64
	handovers    map[gameplayMemberKey]*voodooCharmHandover
	cancel       func()
	pollRevision uint64
}

type voodooCharmHandover struct {
	member gameplayPeerSession
}

func (e *gameplaySessionRegistry) releaseVoodooHandover(
	key gameplayMemberKey, expected *voodooCharmHandover,
) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	e.voodooCharms.releaseHandover(key, expected)
}

func (e *voodooCharmWorld) releaseHandover(
	key gameplayMemberKey, expected *voodooCharmHandover,
) {
	if e.handovers[key] == expected {
		delete(e.handovers, key)
	}
}

func voodooActorIdentity(member gameplayPeerSession) voodooActorKey {
	return voodooActorKey{
		zone: member.zone, member: gameplaySessionMemberKey(member),
		generation: member.generation, objectID: member.deployedObjectID,
		creatureIndex: member.deployedCreatureIndex,
	}
}

func (e *gameplaySessionRegistry) voodooActorsLocked(now time.Time) []voodooActor {
	members := make(map[gameplayMemberKey]gameplayPeerSession)
	for key, handover := range e.voodooCharms.handovers {
		member := handover.member
		actor, isFound := member.zone.Hero().Snapshot(member.binding.UserID, member.generation)
		if !isFound || actor.ObjectID != member.deployedObjectID {
			delete(e.voodooCharms.handovers, key)
			continue
		}
		members[key] = member
	}
	for key, retained := range e.retainedSessions {
		if now.Before(retained.expiresAt) {
			members[key] = retained.peerSession
		}
	}
	for _, member := range e.sessions {
		members[gameplaySessionMemberKey(member)] = member
		delete(e.voodooCharms.handovers, gameplaySessionMemberKey(member))
	}
	actors := make([]voodooActor, 0, len(members))
	for _, member := range members {
		isArena := member.binding.Mode == game.ModeArena && member.isArenaCombatActive
		if (member.zone == nil && !isArena) || member.deployedObjectID == 0 ||
			(!member.stage.IsDungeon() && !member.isRejoinPending) || !member.dungeonSetup.IsCommitted() ||
			member.isZoneTerminal() || member.deployedCreatureIndex >= uint32(len(member.binding.Creatures)) {
			continue
		}
		position := game.Vec3(member.playerPosition)
		if member.playerMotion != nil {
			sample, err := member.playerMotion.SamplePosition(now)
			if err != nil {
				if e.logger != nil {
					e.logger.Printf("RakNet Voodoo aura sample failed user=%d: %v", member.binding.UserID, err)
				}
				continue
			}
			position = game.Vec3{X: sample.X, Y: sample.Y, Z: sample.Z}
		}
		actors = append(actors, voodooActor{
			key: voodooActorIdentity(member), position: position, member: member,
			footprint: member.heroAuraFootprint(),
			hitPoint:  member.deployedHitPoint(), deathRevision: member.voodooDeathRevision,
		})
		actors = append(actors, voodooCompanionActors(member, now)...)
	}
	// Simultaneous first observations have no recovered native ordering. Keep
	// the server's tie deterministic without preferring an Overdrive payload.
	slices.SortFunc(actors, compareVoodooActors)
	return actors
}

func compareVoodooActors(first, second voodooActor) int {
	if first.key.member.gameID < second.key.member.gameID {
		return -1
	}
	if first.key.member.gameID > second.key.member.gameID {
		return 1
	}
	if first.key.member.userID < second.key.member.userID {
		return -1
	}
	if first.key.member.userID > second.key.member.userID {
		return 1
	}
	if first.key.objectID < second.key.objectID {
		return -1
	}
	if first.key.objectID > second.key.objectID {
		return 1
	}
	return 0
}

func (e *gameplaySessionRegistry) refreshVoodooCharmsLocked(now time.Time) {
	if e == nil || e.isClosed {
		return
	}
	actors := e.voodooActorsLocked(now)
	world := &e.voodooCharms
	if world.providers == nil {
		world.providers = make(map[voodooActorKey]*voodooCharmProvider)
		world.owners = make(map[voodooActorKey]voodooActorKey)
		world.deaths = make(map[voodooActorKey]uint64)
	}
	passiveID := util.HashID("VoodooTempestPassive")
	providers := make(map[voodooActorKey]voodooActor)
	targets := make(map[voodooActorKey]voodooActor, len(actors))
	for _, actor := range actors {
		targets[actor.key] = actor
		if world.deaths[actor.key] != actor.deathRevision {
			delete(world.owners, actor.key)
		}
		world.deaths[actor.key] = actor.deathRevision
		if !actor.isCompanion && actor.hitPoint > 0 &&
			(actor.member.binding.Creatures[actor.key.creatureIndex].PassiveAbility == passiveID ||
				actor.member.hasBorrowedPassive(passiveID, now)) {
			providers[actor.key] = actor
		}
	}
	// Process exits before new enters; cleanup removes only this provider's
	// accepted child, leaving other providers' rejected contacts unchanged.
	for key, provider := range world.providers {
		source, isSourceFound := providers[key]
		if !isSourceFound || provider.deathRevision != source.deathRevision ||
			source.member.isOverdriveActiveAt(now) != provider.isOverdrive {
			world.removeProvider(key)
			continue
		}
		for targetKey := range provider.contacts {
			target, isTargetFound := targets[targetKey]
			if !isTargetFound || !source.isAlly(&target) ||
				target.footprint.AuraDistance(source.position, target.position, 1) > provider.radius {
				world.removeContact(key, targetKey)
			}
		}
	}
	for targetKey := range world.owners {
		target, isTargetFound := targets[targetKey]
		if !isTargetFound || target.hitPoint <= 0 {
			delete(world.owners, targetKey)
		}
	}
	for targetKey := range world.deaths {
		if _, isTargetFound := targets[targetKey]; !isTargetFound {
			delete(world.deaths, targetKey)
		}
	}
	for _, source := range actors {
		if _, isProvider := providers[source.key]; !isProvider {
			continue
		}
		provider := world.providers[source.key]
		if provider == nil {
			provider = &voodooCharmProvider{radius: 8, charm: voodooCharmReturn{manaRatio: 0.02}, contacts: make(map[voodooActorKey]bool)}
			provider.deathRevision = source.deathRevision
			provider.isOverdrive = source.member.isOverdriveActiveAt(now)
			if provider.isOverdrive {
				provider.radius = 12
				provider.charm = voodooCharmReturn{manaRatio: 0.04, healthRatio: 0.04}
			}
			world.providers[source.key] = provider
		}
		for _, target := range actors {
			if !source.isAlly(&target) ||
				target.footprint.AuraDistance(source.position, target.position, 1) > provider.radius ||
				target.hitPoint <= 0 {
				continue
			}
			if _, isInside := provider.contacts[target.key]; isInside {
				continue
			}
			// AuraUtils validates a living friend before recording even a
			// rejected modifier request. Death of an existing contact still
			// preserves that contact until its ordinary exit.
			provider.contacts[target.key] = false
			if _, isOwned := world.owners[target.key]; isOwned {
				continue
			}
			provider.contacts[target.key] = true
			world.owners[target.key] = source.key
		}
	}
	if len(world.providers) == 0 {
		if world.cancel != nil {
			world.cancel()
			world.cancel = nil
			world.pollRevision++
		}
		return
	}
	if world.cancel == nil && e.timer != nil {
		world.pollRevision++
		step := voodooCharmPoll{registry: e, revision: world.pollRevision}
		cancel, err := e.timer.Schedule(voodooCharmPollInterval, step.execute)
		if err != nil {
			if e.logger != nil {
				e.logger.Printf("RakNet Voodoo aura scheduling failed: %v", err)
			}
			return
		}
		world.cancel = cancel
	}
}

func (e *voodooCharmWorld) removeContact(providerKey, targetKey voodooActorKey) {
	if e.owners[targetKey] == providerKey {
		delete(e.owners, targetKey)
	}
	delete(e.providers[providerKey].contacts, targetKey)
}

func (e *voodooCharmWorld) removeProvider(providerKey voodooActorKey) {
	provider := e.providers[providerKey]
	if provider == nil {
		return
	}
	for targetKey := range provider.contacts {
		e.removeContact(providerKey, targetKey)
	}
	delete(e.providers, providerKey)
}

type voodooCharmPoll struct {
	registry *gameplaySessionRegistry
	revision uint64
}

func (e voodooCharmPoll) execute() {
	e.registry.mutex.Lock()
	defer e.registry.mutex.Unlock()
	if e.revision != e.registry.voodooCharms.pollRevision {
		return
	}
	e.registry.voodooCharms.cancel = nil
	e.registry.refreshVoodooCharmsLocked(e.registry.now())
}

func (e *gameplaySessionRegistry) voodooCharmReturn(member gameplayPeerSession) voodooCharmReturn {
	return e.voodooCharmActorReturn(voodooActorIdentity(member))
}

func (e *gameplaySessionRegistry) voodooCharmActorReturn(key voodooActorKey) voodooCharmReturn {
	e.refreshVoodooCharmsLocked(e.now())
	providerKey, isFound := e.voodooCharms.owners[key]
	if !isFound {
		return voodooCharmReturn{}
	}
	provider := e.voodooCharms.providers[providerKey]
	if provider == nil {
		return voodooCharmReturn{}
	}
	return provider.charm
}
