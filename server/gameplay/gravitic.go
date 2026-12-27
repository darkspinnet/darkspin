package gameplay

import (
	"fmt"
	"math"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
	"github.com/darkspinnet/darkspin/server/raknet"
	"github.com/darkspinnet/darkspin/server/sim"
	"github.com/darkspinnet/darkspin/server/util"
	"github.com/darkspinnet/darkspin/server/zone"
	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
	npcraknet "github.com/darkspinnet/darkspin/server/zone/npc/raknet103"
)

func graviticProjectileGeometry(plan zonenpc.SpawnPlan, halfExtent sim.Position) zonenpc.ProjectileGeometry {
	scale := plan.PlacementScale
	if scale <= 0 {
		scale = 1
	}
	// Rotate the authored 8x10 base into a world-space collision envelope.
	sine, cosine := math.Sincos(float64(plan.Rotation.Z) * math.Pi / 180)
	x := float32(4*math.Abs(cosine)+5*math.Abs(sine)) * scale
	y := float32(4*math.Abs(sine)+5*math.Abs(cosine)) * scale
	return zonenpc.ProjectileGeometry{
		ProjectileHalfExtent: halfExtent,
		TargetMinimum:        sim.Position{X: -x, Y: -y},
		TargetMaximum:        sim.Position{X: x, Y: y, Z: 2.5 * scale},
	}
}

type graviticSlow struct {
	movement    float32
	attack      float32
	isNomadDrag bool
	fieldID     uint32
	rank        uint32
}

type heroStabilizerContacts struct {
	world       *zone.Zone
	objectID    uint32
	resistances map[uint32]bool
}

// Build 103's SimpleAuraFns requests the stabilizer's slow on entry and
// drops that source's handle on exit. Keep a failed Surefooted admission
// until exit too, so remaining in the field cannot reroll it on each poll.
func (e *gameplayPeerSession) updateStabilizerContacts(fields []graviticField, position game.Vec3, isStatusEligible bool) bool {
	previous := e.stabilizerContacts
	contacts := heroStabilizerContacts{world: e.zone, objectID: e.deployedObjectID}
	if previous.world != contacts.world || previous.objectID != contacts.objectID {
		previous = heroStabilizerContacts{}
	}
	isAdmitted := false
	for _, field := range fields {
		if field.stabilizerObjectID == 0 || e.heroAuraFootprint().AuraDistance(field.position, position, 1) > field.radius {
			continue
		}
		isResisted, isKnown := previous.resistances[field.stabilizerObjectID]
		if !isKnown {
			if !isStatusEligible {
				// Preserve the shared status gate without consuming a roll
				// before the hero can receive the slow.
				continue
			}
			isResisted = e.rollsSurefooted(e.zone.NPCRandom())
		}
		if contacts.resistances == nil {
			contacts.resistances = make(map[uint32]bool)
		}
		contacts.resistances[field.stabilizerObjectID] = isResisted
		isAdmitted = isAdmitted || !isResisted
	}
	e.stabilizerContacts = contacts
	return isAdmitted && !e.hasChainEquipmentImmunity(equipmentSlowImmunity)
}

func (e graviticSlow) modifierGUID() uint32 {
	if e.isNomadDrag {
		return util.HashID("NomadDragSphere")
	}
	return util.HashID("ZelemSlow")
}

func (e graviticSlow) effectAsset() uint32 {
	if e.isNomadDrag {
		return util.HashID("status_slowed.ServerEventDef")
	}
	return util.HashID("status_snared.ServerEventDef")
}

func (e *gameplayPeerSession) deployedGraviticSlow() graviticSlow {
	if e.graviticSlowObjectID == 0 || e.graviticSlowObjectID != e.deployedObjectID {
		return graviticSlow{}
	}
	return e.graviticSlow
}

// Poll each member independently, including stationary heroes whose nearby
// stabilizer was destroyed by an ally. Overlapping fields apply only one slow.
func (e gameplayPendingRuntime) pollGraviticFields(packet raknet.Packet) ([][]byte, error) {
	sessionKey := packet.Address.String()
	e.registry.mutex.Lock()
	member, isFound := e.registry.sessions[sessionKey]
	if !isFound || member.transportGeneration != packet.TransportGeneration ||
		member.zone == nil || !member.stage.IsDungeon() ||
		!member.dungeonSetup.IsCommitted() || member.isRejoinPending ||
		member.isZoneTerminal() {
		e.registry.mutex.Unlock()
		return nil, nil
	}
	now := e.now()
	if member.playerMotion != nil {
		var force sim.Position
		if member.zone.NPCs().HasGravityFields() && member.deployedObjectID != 0 &&
			member.deployedHitPoint() > 0 && !member.isHeroSelectionPending && member.heroCharge == nil &&
			member.heroQuantumBlink == nil && !member.isKnockbackActive(now) {
			position, sampleErr := member.playerMotion.SamplePosition(now)
			if sampleErr != nil {
				e.registry.mutex.Unlock()
				return nil, fmt.Errorf("gravitySample: %w", sampleErr)
			}
			force = member.zone.NPCs().MoverGravity(game.Vec3(position), member.deployedCampaignActorFootprintRadius(), now)
		}
		gravityErr := member.playerMotion.SetGravity(now, force)
		if gravityErr != nil {
			e.registry.mutex.Unlock()
			return nil, fmt.Errorf("gravitySpeed: %w", gravityErr)
		}
	}
	packets, err := e.updateSinkholeContactLocked(&member, now)
	if err != nil {
		e.registry.mutex.Unlock()
		return nil, fmt.Errorf("sinkholeContact: %w", err)
	}
	graviticPackets, err := e.updateGraviticContactLocked(&member, now)
	if err != nil {
		e.registry.mutex.Unlock()
		return nil, fmt.Errorf("graviticContact: %w", err)
	}
	e.registry.sessions[sessionKey] = member
	for _, objectID := range member.zone.NPCs().RetireGravityOrbFeeds(now) {
		beamPacket, marshalErr := npcraknet.GravityOrbFeedRemoval(objectID)
		if marshalErr != nil {
			e.registry.mutex.Unlock()
			return nil, fmt.Errorf("gravityFeedRetire: %w", marshalErr)
		}
		packets = append(packets, beamPacket)
	}
	for _, objectID := range member.zone.NPCs().RetireGravityFields(now) {
		fieldPacket, marshalErr := marshalGravityField(objectID, zonenpc.GravityField{})
		if marshalErr != nil {
			e.registry.mutex.Unlock()
			return nil, fmt.Errorf("gravityRetire: %w", marshalErr)
		}
		packets = append(packets, fieldPacket)
	}
	e.registry.mutex.Unlock()
	packets = append(packets, graviticPackets...)
	err = publishCampaignPeersAfterCommit(e.registry, packet, packets)
	if err != nil {
		return nil, fmt.Errorf("graviticPublish: %w", err)
	}
	return packets, nil
}

func (e gameplayPendingRuntime) updateGraviticContactLocked(
	member *gameplayPeerSession, now time.Time,
) ([][]byte, error) {
	fields := make([]graviticField, 0)
	for _, plan := range member.zone.FixturePlans() {
		if !zonenpc.IsGraviticStabilizer(plan) {
			continue
		}
		stabilizer, isFound := member.zone.NPCs().NPC(plan.ObjectID)
		if isFound && !stabilizer.IsDefeated && stabilizer.HitPoint > 0 {
			fields = append(fields, graviticField{position: stabilizer.Plan.Position, radius: zonenpc.GraviticFieldRadius,
				slow: graviticSlow{movement: zonenpc.GraviticMovementSpeedBuff}, stabilizerObjectID: stabilizer.Plan.ObjectID})
		}
	}
	for _, sourceMember := range e.registry.sessions {
		if sourceMember.zone != member.zone {
			continue
		}
		for _, shield := range sourceMember.campaignNPCDragShields {
			if now.Before(shield.expiresAt) {
				rank := max(int32(1), min(int32(3), shield.rank))
				fields = append(fields, graviticField{position: shield.position, radius: shield.radius,
					slow: graviticSlow{movement: -0.5, attack: [...]float32{-0.33, -0.4, -0.5}[rank-1],
						isNomadDrag: true, fieldID: shield.objectID, rank: uint32(rank)}})
			}
		}
	}
	member.nomadDragPoll++
	packets, err := e.updateGraviticProjectilesLocked(member, fields, now)
	if err != nil {
		return nil, fmt.Errorf("graviticProjectiles: %w", err)
	}
	companionPackets, err := e.updateNomadDragCompanionsLocked(member, fields, now)
	if err != nil {
		return nil, fmt.Errorf("nomadDragCompanions: %w", err)
	}
	packets = append(packets, companionPackets...)
	defer member.pruneNomadDragContacts()
	if len(fields) == 0 && member.graviticSlowObjectID == 0 {
		member.stabilizerContacts = heroStabilizerContacts{}
		return packets, nil
	}
	position := game.Vec3(member.playerPosition)
	if member.playerMotion != nil {
		sampledPosition, err := member.playerMotion.SamplePosition(now)
		if err != nil {
			return nil, fmt.Errorf("graviticPosition: %w", err)
		}
		position = game.Vec3(sampledPosition)
	}
	nextObjectID := uint32(0)
	var nextSlow graviticSlow
	isHeroPresent := member.deployedObjectID != 0 && member.deployedHitPoint() > 0 && !member.isHeroSelectionPending
	isStatusEligible := isHeroPresent && !e.damage.npc.isContactStatusImmuneLocked(member, member.deployedObjectID)
	isStabilizerAdmitted := false
	if isHeroPresent {
		isStabilizerAdmitted = member.updateStabilizerContacts(fields, position, isStatusEligible)
	} else {
		member.stabilizerContacts = heroStabilizerContacts{}
	}
	if isStatusEligible {
		nextSlow = member.graviticActorContact(fields, member.deployedObjectID, position)
		if !nextSlow.isNomadDrag && !isStabilizerAdmitted {
			nextSlow = graviticSlow{}
		}
		if nextSlow.movement != 0 {
			nextObjectID = member.deployedObjectID
		}
	}
	previousObjectID := member.graviticSlowObjectID
	isSpeedCurrent := previousObjectID == nextObjectID && member.graviticSlow == nextSlow && member.isGraviticSpeedPresented
	if isSpeedCurrent && (nextObjectID == 0 || member.isGraviticEffectAttached) {
		return packets, nil
	}
	presentationPackets, err := e.updateGraviticPresentationLocked(member, nextObjectID, nextSlow)
	if err != nil {
		return nil, fmt.Errorf("graviticPresentation: %w", err)
	}
	packets = append(packets, presentationPackets...)
	if isSpeedCurrent {
		return packets, nil
	}
	member.graviticSlowObjectID = nextObjectID
	member.graviticSlow = nextSlow
	// Also clear a switched-out hero, so returning to that squad slot cannot
	// inherit a field it no longer occupies.
	if previousObjectID != 0 && previousObjectID != member.deployedObjectID {
		previousMember := *member
		previousMember.deployedObjectID = previousObjectID
		previousPacket, err := marshalGraviticSpeed(previousMember)
		if err != nil {
			return nil, fmt.Errorf("graviticPrevious: %w", err)
		}
		packets = append(packets, previousPacket)
	}
	if member.deployedObjectID == 0 {
		member.isGraviticSpeedPresented = true
		return packets, nil
	}
	currentPacket, err := marshalGraviticSpeed(*member)
	if err != nil {
		return nil, fmt.Errorf("graviticCurrent: %w", err)
	}
	if member.playerMotion != nil {
		increase := max(float32(-0.9),
			e.registry.passiveMovementIncrease(*member)+member.enemyMovementSpeedBuff())
		err = member.playerMotion.SetSpeed(now, member.heroMovementSpeed()*(1+increase))
		if err != nil {
			return nil, fmt.Errorf("graviticMotion: %w", err)
		}
	}
	member.isGraviticSpeedPresented = true
	return append(packets, currentPacket), nil
}

func (e gameplayPendingRuntime) updateGraviticPresentationLocked(
	member *gameplayPeerSession, nextObjectID uint32, nextSlow graviticSlow,
) ([][]byte, error) {
	messages := make([]raknet.ApplicationMessage, 0, 2)
	isReplacing := member.graviticSlowObjectID != nextObjectID || member.graviticSlow.isNomadDrag != nextSlow.isNomadDrag ||
		member.graviticSlow.fieldID != nextSlow.fieldID
	if member.graviticModifierID != 0 && isReplacing {
		messages = append(messages, raknet.ModifierDeletedMessage{
			TargetID: member.graviticSlowObjectID, InstanceID: member.graviticModifierID,
		})
		err := e.modifierPool.Release(member.graviticModifierID)
		if err != nil {
			return nil, fmt.Errorf("graviticHeroRelease: %w", err)
		}
		member.graviticModifierID = 0
	}
	if member.isGraviticEffectAttached && isReplacing {
		messages = append(messages, raknet.AttachedEffectMessage{
			ObjectID: member.graviticSlowObjectID, Slot: member.graviticEffectSlot + 1,
			IsRemovalRequested: true, IsHardStop: true,
		})
		isReleased := e.effectPool.Release(member.graviticSlowObjectID, member.graviticEffectSlot)
		if !isReleased {
			// Hero switching can already have released all of the old hero's slots.
			e.logger.Printf("Gravitic effect slot already retired object=%d", member.graviticSlowObjectID)
		}
		member.isGraviticEffectAttached = false
	}
	if nextObjectID != 0 {
		isNewModifier := member.graviticModifierID == 0
		if isNewModifier {
			instanceID, err := e.modifierPool.Allocate()
			if err != nil {
				return nil, fmt.Errorf("graviticHeroAllocate: %w", err)
			}
			member.graviticModifierID = instanceID
		}
		if isNewModifier || !member.isGraviticSpeedPresented {
			messages = append(messages, raknet.ModifierCreatedMessage{
				TargetID: nextObjectID, ModifierGUID: nextSlow.modifierGUID(),
				InstanceID: member.graviticModifierID, StackCount: 1, StartMilliseconds: 1,
			})
		}
		if !member.isGraviticEffectAttached {
			slot, isAllocated := e.effectPool.Allocate(nextObjectID)
			if isAllocated {
				member.graviticEffectSlot = slot
				member.isGraviticEffectAttached = true
			}
		}
		// The authored statusFootEffect owns the entry and sustained visual;
		// removing the attachment stops its looping effect.
		// Slot pressure may defer only the cosmetic attachment, never the
		// modifier, authoritative slow or peer. A later poll retries it.
		if member.isGraviticEffectAttached {
			messages = append(messages, raknet.AttachedEffectMessage{
				ObjectID: nextObjectID, Slot: member.graviticEffectSlot + 1,
				Asset: nextSlow.effectAsset(), IsForceAttached: true,
			})
		}
	}
	packets := make([][]byte, 0, len(messages))
	for _, message := range messages {
		packet, err := raknet.MarshalApplication(message)
		if err != nil {
			return nil, fmt.Errorf("graviticEffectMarshal: %w", err)
		}
		packets = append(packets, packet)
	}
	return packets, nil
}

func marshalGraviticSpeed(member gameplayPeerSession) ([]byte, error) {
	packet, err := member.marshalHeroSlowAttributes(
		member.deployedObjectID, member.enemyAttackSpeed(), member.enemyMovementSpeedBuff(),
	)
	if err != nil {
		return nil, fmt.Errorf("graviticAttribute: %w", err)
	}
	return packet, nil
}
