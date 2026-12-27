package gameplay

import (
	"errors"
	"fmt"
	"log"
	"sync"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

type channelEffectSlot struct {
	objectID uint32
	slot     uint8
}

var errChannelAttachmentCapacity = errors.New("channel attachment capacity unavailable")

// Held NPC presentation uses wire slots 5–11, between the fixed NPC
// presentation slots. The pool coordinates these leases with other effects.
const npcFirstPresentationSlot = 4
const npcPresentationSlotLimit = 11

// channelEffects owns one channel's exact attachments from allocation through
// their final recipient commits. Retire is safe while registry.mutex is held.
type channelEffects struct {
	mutex               sync.Mutex
	world               *zone.Zone
	arenaGameID         uint32
	pool                *attachedEffectPool
	slots               []channelEffectSlot
	creationPackets     [][]byte
	isPublished         bool
	isRetired           bool
	drainerWarningStage uint8
	packflyBoostAsset   string
	affixPresentation   zonenpc.AffixPresentation
	nashiraSplitToken   uint32
	isIntroAttachment   bool
	isDrifterAura       bool
	isBriarSnare        bool
}

func (e *gameplaySessionRegistry) allocateNPCPresentationLocked(
	world *zone.Zone, pool *attachedEffectPool, objectID uint32,
) (*channelEffects, error) {
	slot, isAllocated := pool.AllocateHeldWithin(objectID, npcFirstPresentationSlot, npcPresentationSlotLimit)
	if !isAllocated {
		return nil, fmt.Errorf("npcSlot: %w", e.channelCapacityErrorLocked(objectID))
	}
	effects := &channelEffects{world: world, pool: pool,
		slots: []channelEffectSlot{{objectID: objectID, slot: slot}}}
	e.channelEffects = append(e.channelEffects, effects)
	return effects, nil
}

func (e *channelEffects) isPresentationObsolete() bool {
	return e.isDrainerWarningObsolete() || e.isPackflyBoostObsolete() ||
		e.isAffixPresentationObsolete() || e.isNashiraSplitShaderObsolete() || e.isIntroductionEffectObsolete() ||
		e.isDrifterAuraObsolete() || e.isBriarSnareObsolete()
}

func (e *gameplaySessionRegistry) publishNPCAttachmentLocked(world *zone.Zone, pool *attachedEffectPool,
	objectID uint32, asset string,
) (*channelEffects, error) {
	effects, err := e.allocateNPCPresentationLocked(world, pool, objectID)
	if err != nil {
		return nil, fmt.Errorf("npcAttachmentSlot: %w", err)
	}
	packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
		Slot: effects.slots[0].slot + 1, ObjectID: objectID,
		Asset: util.HashID(asset), IsForceAttached: true,
	})
	if err == nil {
		err = e.publishChannelEffectsLocked(effects, [][]byte{packet})
	}
	if err != nil {
		effects.Retire()
		return nil, fmt.Errorf("npcAttachmentPublish: %w", err)
	}
	return effects, nil
}

func (e *channelEffects) Retire() {
	if e == nil {
		return
	}
	e.mutex.Lock()
	e.isRetired = true
	e.mutex.Unlock()
}

func (e *channelEffects) Slots() []channelEffectSlot {
	if e == nil {
		return nil
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	return append([]channelEffectSlot(nil), e.slots...)
}

// The caller holds registry.mutex. AllocateHeld makes pool ownership atomic
// even if unrelated actor cleanup is operating directly on the slot pool.
func (e *gameplaySessionRegistry) allocateChannelEffectsLocked(world *zone.Zone, pool *attachedEffectPool, objectIDs []uint32) (*channelEffects, error) {
	effects, err := e.allocateChannelRealmLocked(world, 0, pool, objectIDs)
	if err != nil {
		return nil, fmt.Errorf("channelWorld: %w", err)
	}
	return effects, nil
}

func (e *gameplaySessionRegistry) allocateAbilityChannelEffectsLocked(member gameplayPeerSession, pool *attachedEffectPool, objectIDs []uint32) (*channelEffects, error) {
	gameID := arenaAbilityGameID(member)
	if gameID != 0 {
		match := e.arenaMatches[gameID]
		if match == nil || !match.isCombatActive || !member.isArenaCombatActive {
			return nil, errors.New("channel arena unavailable")
		}
	}
	effects, err := e.allocateChannelRealmLocked(member.zone, gameID, pool, objectIDs)
	if err != nil {
		return nil, fmt.Errorf("channelRealm: %w", err)
	}
	return effects, nil
}

func (e *gameplaySessionRegistry) allocateChannelRealmLocked(world *zone.Zone, arenaGameID uint32, pool *attachedEffectPool, objectIDs []uint32) (*channelEffects, error) {
	if e.isClosed || (world == nil && arenaGameID == 0) || pool == nil || len(objectIDs) == 0 {
		return nil, errors.New("channel effect allocation unavailable")
	}
	effects := &channelEffects{world: world, arenaGameID: arenaGameID, pool: pool}
	for _, objectID := range objectIDs {
		slot, isAllocated := pool.AllocateHeld(objectID)
		if !isAllocated {
			effects.commit()
			return nil, e.channelCapacityErrorLocked(objectID)
		}
		effects.slots = append(effects.slots, channelEffectSlot{objectID: objectID, slot: slot})
	}
	e.channelEffects = append(e.channelEffects, effects)
	return effects, nil
}

// Called only on exhaustion with registry.mutex held. Preserve ownership
// details in ordinary logs even when sync snapshots are disabled.
func (e *gameplaySessionRegistry) channelCapacityErrorLocked(objectID uint32) error {
	activeSlotCount, retiredSlotCount, removalSlotCount := 0, 0, 0
	for _, effects := range e.channelEffects {
		effects.mutex.Lock()
		for _, attachment := range effects.slots {
			if attachment.objectID != objectID {
				continue
			}
			if effects.isRetired {
				retiredSlotCount++
			} else {
				activeSlotCount++
			}
		}
		effects.mutex.Unlock()
	}
	for _, removal := range e.channelRemovals {
		for _, attachment := range removal.effects.slots {
			if attachment.objectID == objectID {
				removalSlotCount++
			}
		}
	}
	return fmt.Errorf("channelObject[%d] active=%d retired=%d pending_removal=%d: %w",
		objectID, activeSlotCount, retiredSlotCount, removalSlotCount, errChannelAttachmentCapacity)
}

func (e *channelEffects) contains(member gameplayPeerSession) bool {
	if e.arenaGameID != 0 {
		return member.binding.Mode == game.ModeArena && member.binding.GameID == e.arenaGameID
	}
	return e.world != nil && member.zone == e.world
}

func (e *channelEffects) isCreationBlocked(member gameplayPeerSession) bool {
	if e.arenaGameID == 0 || (member.dungeonSetup.IsCommitted() && !member.isRejoinPending) {
		return false
	}
	e.mutex.Lock()
	defer e.mutex.Unlock()
	// Retirement flushes an old create/removal pair before the round branch.
	// Active effects must wait for the recipient's actor baseline on rejoin.
	return !e.isRetired
}

// All slot-bearing creates and removals use the same recipient FIFO. A direct
// response must never publish a create after this channel's removal batch.
func (e *gameplaySessionRegistry) publishChannelEffectsLocked(effects *channelEffects, packets [][]byte) error {
	if effects == nil || len(packets) == 0 || e.isClosed {
		return errors.New("channel effect publication unavailable")
	}
	effects.mutex.Lock()
	defer effects.mutex.Unlock()
	if effects.isRetired || effects.isPublished {
		return errors.New("channel effect publication replaced")
	}
	effects.isPublished = true
	effects.creationPackets = clonePendingPackets(packets)
	for sessionKey, member := range e.sessions {
		if !effects.contains(member) || member.isZoneTerminal() {
			continue
		}
		member.queueChannelCreation(effects)
		member.channelRegistry = e
		e.sessions[sessionKey] = member
	}
	for _, retained := range e.retainedSessions {
		if effects.contains(retained.peerSession) && !retained.peerSession.isZoneTerminal() {
			retained.peerSession.channelRegistry = e
			retained.peerSession.queueChannelCreation(effects)
		}
	}
	return nil
}

func (e *gameplayPeerSession) queueChannelCreation(effects *channelEffects) {
	if e.binding.IsServerBot {
		return
	}
	for _, batch := range e.pendingPacketBatches {
		if batch.channelCreation == effects {
			return
		}
	}
	e.nextPendingPacketID++
	e.pendingPacketBatches = append(e.pendingPacketBatches, pendingPeerPacketBatch{
		id: e.nextPendingPacketID, packets: clonePendingPackets(effects.creationPackets),
		isCampaignPresentation: e.binding.Mode != game.ModeArena, channelCreation: effects,
	})
}

// Rejoin already holds registry.mutex and passes the freshly indexed aggregate.
// A retired lease cannot append a create after its queued removal.
func (e *gameplaySessionRegistry) replayChannelEffectsLocked(member *gameplayPeerSession) {
	if member == nil {
		return
	}
	for _, effects := range e.channelEffects {
		if !effects.contains(*member) {
			continue
		}
		effects.mutex.Lock()
		if effects.isPublished && !effects.isRetired && !effects.isPresentationObsolete() {
			member.queueChannelCreation(effects)
			member.channelRegistry = e
		}
		effects.mutex.Unlock()
	}
}

type channelDelivery struct {
	userID      uint64
	generation  uint64
	isQueued    bool
	isCommitted bool
}

type channelRemoval struct {
	effects    *channelEffects
	packets    [][]byte
	deliveries []*channelDelivery
}

func (e *gameplayPeerSession) queueChannelRemoval(packets [][]byte, delivery *channelDelivery) {
	if delivery.isQueued || delivery.isCommitted {
		return
	}
	delivery.isQueued = true
	e.nextPendingPacketID++
	e.pendingPacketBatches = append(e.pendingPacketBatches, pendingPeerPacketBatch{
		id: e.nextPendingPacketID, packets: clonePendingPackets(packets),
		isCampaignPresentation: e.binding.Mode != game.ModeArena, channelRemoval: delivery,
	})
}

func (e *channelEffects) removalPackets() ([][]byte, error) {
	packets := make([][]byte, 0, len(e.slots))
	for _, attachment := range e.slots {
		packet, err := raknet.MarshalApplication(raknet.AttachedEffectMessage{
			ObjectID: attachment.objectID, Slot: attachment.slot + 1,
			IsRemovalRequested: true, IsHardStop: true,
		})
		if err != nil {
			return nil, fmt.Errorf("channelRemoval: %w", err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func (e *channelEffects) commit() {
	for _, attachment := range e.slots {
		isCommitted := e.pool.CommitRemoval(attachment.objectID, attachment.slot)
		if !isCommitted {
			log.Printf("Channel attachment commit lost object=%d slot=%d", attachment.objectID, attachment.slot)
		}
	}
}

// The caller holds registry.mutex. Encoding failure retains the lease for the
// next drain; neither a marshal error nor queue pressure can release a slot.
func (e *gameplaySessionRegistry) commitChannelRemovalsLocked() {
	effectsList := e.channelEffects[:0]
	for _, effects := range e.channelEffects {
		effects.mutex.Lock()
		isRetired := effects.isRetired || effects.isPresentationObsolete()
		effects.isRetired = isRetired
		isPublished := effects.isPublished
		effects.mutex.Unlock()
		if !isRetired && !e.isClosed {
			effectsList = append(effectsList, effects)
			continue
		}
		if !isPublished || e.isClosed {
			effects.commit()
			continue
		}
		packets, err := effects.removalPackets()
		if err != nil {
			log.Printf("Channel removal retained after encoding failure: %v", err)
			effectsList = append(effectsList, effects)
			continue
		}
		removal := &channelRemoval{effects: effects, packets: packets}
		if effects.arenaGameID == 0 {
			for _, member := range effects.world.Snapshot().Members {
				// Bots are authoritative actors, not transport recipients. They
				// can never commit a delivery and must not retain native slots.
				if member.IsServerBot {
					continue
				}
				removal.deliveries = append(removal.deliveries, &channelDelivery{userID: member.UserID, generation: member.PeerGeneration})
			}
		} else {
			for _, member := range e.sessions {
				removal.addRecipient(member)
			}
			for _, retained := range e.retainedSessions {
				removal.addRecipient(retained.peerSession)
			}
		}
		e.channelRemovals = append(e.channelRemovals, removal)
	}
	e.channelEffects = effectsList
	removals := e.channelRemovals[:0]
	for _, removal := range e.channelRemovals {
		e.queuePendingChannelRemovalLocked(removal)
		if !e.isClosed && removal.isPendingLocked(e) {
			removals = append(removals, removal)
			continue
		}
		removal.effects.commit()
	}
	e.channelRemovals = removals
}

func (e *channelRemoval) addRecipient(member gameplayPeerSession) {
	if member.binding.IsServerBot || !e.effects.contains(member) || e.delivery(member.binding.UserID, member.generation) != nil {
		return
	}
	e.deliveries = append(e.deliveries, &channelDelivery{userID: member.binding.UserID, generation: member.generation})
}

func (e *channelRemoval) delivery(userID uint64, generation uint64) *channelDelivery {
	for _, delivery := range e.deliveries {
		if delivery.userID == userID && delivery.generation == generation {
			return delivery
		}
	}
	return nil
}

func (e *gameplaySessionRegistry) queuePendingChannelRemovalLocked(removal *channelRemoval) {
	for sessionKey, member := range e.sessions {
		if !removal.effects.contains(member) {
			continue
		}
		delivery := removal.delivery(member.binding.UserID, member.generation)
		if delivery == nil || delivery.isQueued || delivery.isCommitted {
			continue
		}
		member.queueChannelRemoval(removal.packets, delivery)
		member.channelRegistry = e
		e.sessions[sessionKey] = member
	}
	for _, retained := range e.retainedSessions {
		member := &retained.peerSession
		if !removal.effects.contains(*member) {
			continue
		}
		delivery := removal.delivery(member.binding.UserID, member.generation)
		if delivery != nil && !delivery.isQueued && !delivery.isCommitted {
			member.queueChannelRemoval(removal.packets, delivery)
			member.channelRegistry = e
		}
	}
}

func (e *channelRemoval) isPendingLocked(registry *gameplaySessionRegistry) bool {
	for _, delivery := range e.deliveries {
		if delivery.isCommitted {
			continue
		}
		if e.effects.arenaGameID != 0 {
			for _, member := range registry.sessions {
				if !member.binding.IsServerBot && e.effects.contains(member) && member.binding.UserID == delivery.userID && member.generation == delivery.generation {
					return true
				}
			}
			for _, retained := range registry.retainedSessions {
				member := retained.peerSession
				if !member.binding.IsServerBot && e.effects.contains(member) && member.binding.UserID == delivery.userID && member.generation == delivery.generation {
					return true
				}
			}
			continue
		}
		for _, member := range e.effects.world.Snapshot().Members {
			if !member.IsServerBot && member.UserID == delivery.userID && member.PeerGeneration == delivery.generation {
				return true
			}
		}
	}
	return false
}

// Called after transport/world detachment without registry.mutex held. The
// feature pointer survives pruning channel maps so departed deliveries settle.
func (e *gameplayPeerSession) settleChannelRemovals() {
	if e == nil || e.channelRegistry == nil {
		return
	}
	e.channelRegistry.mutex.Lock()
	e.channelRegistry.commitChannelRemovalsLocked()
	e.channelRegistry.mutex.Unlock()
}
