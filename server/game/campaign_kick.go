package game

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

const campaignKickDuration = 30 * time.Second

type campaignKickVote uint8

const (
	kickEligible campaignKickVote = iota
	kickPrompted
	kickYes
	kickNo
)

type campaignKickBallot struct {
	targetID   int64
	targetSlot uint16
	deadline   time.Time
	nextStart  time.Time
	votes      map[int64]campaignKickVote
}

type CampaignKickCheckpoint interface {
	ExcludeCampaignMember(context.Context, uint64, uint64) error
}

type CampaignKickPublisher interface {
	PublishCampaignKick(*Instance, uint32, int64, []int64) error
}

func (e *GameplayJoin) UseCampaignKick(checkpoint CampaignKickCheckpoint, publisher CampaignKickPublisher) {
	e.kickCheckpoint = checkpoint
	e.kickPublisher = publisher
}

func (e *GameplayJoin) campaignKickGame(binding GameplayBinding) *Instance {
	if e == nil || e.gameManager == nil || e.kickCheckpoint == nil || e.kickPublisher == nil ||
		binding.Mode != ModeChain || binding.IsServerBot || binding.UserID == 0 {
		return nil
	}
	return e.gameManager.Game(binding.GameID)
}

// CampaignKickPrompt exposes a ballot only to its frozen human electorate.
// Build 103 has no ballot ID and can leave a dialog open for 30 s after delivery.
func (e *GameplayJoin) CampaignKickPrompt(binding GameplayBinding) (uint16, bool) {
	instance := e.campaignKickGame(binding)
	if instance == nil {
		return 0, false
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	now := time.Now()
	ballot := &instance.kickBallot
	userID := int64(binding.UserID)
	vote, isEligible := ballot.votes[userID]
	if !isEligible || vote != kickEligible || ballot.targetID == 0 || !now.Before(ballot.deadline) ||
		instance.Info.State != StateInGame || instance.RunSeed != binding.RunSeed {
		return 0, false
	}
	ballot.votes[userID] = kickPrompted
	ballot.nextStart = now.Add(campaignKickDuration)
	return ballot.targetSlot, true
}

// A non-nil target starts a ballot and counts as the requester's affirmative
// vote. Answers are accepted once, and only after that player was prompted.
func (e *GameplayJoin) VoteCampaignKick(ctx context.Context, binding GameplayBinding, targetSlot *uint16, isYes bool) error {
	instance := e.campaignKickGame(binding)
	if instance == nil {
		return nil
	}
	instance.mu.Lock()
	actorID := int64(binding.UserID)
	actorSlot, isMember := instance.slots[actorID]
	if !isMember || actorSlot != binding.Slot || instance.RunSeed != binding.RunSeed ||
		instance.Info.Mode != ModeChain || instance.Info.State != StateInGame {
		instance.mu.Unlock()
		return nil
	}
	ballot := &instance.kickBallot
	if !instance.castCampaignKickLocked(actorID, targetSlot, isYes, time.Now()) {
		instance.mu.Unlock()
		return nil
	}
	targetID := ballot.targetID
	err := e.kickCheckpoint.ExcludeCampaignMember(ctx, uint64(instance.ID), uint64(targetID))
	if err != nil {
		ballot.targetID = 0
		instance.mu.Unlock()
		return fmt.Errorf("kickCheckpoint: %w", err)
	}
	memberIDs := make([]int64, 0, len(instance.players))
	for memberID := range instance.players {
		memberIDs = append(memberIDs, memberID)
	}
	partyID := instance.campaignKickPartyLocked(targetID)
	if instance.kickedMembers == nil {
		instance.kickedMembers = make(map[int64]struct{})
	}
	instance.kickedMembers[targetID] = struct{}{}
	target := instance.removePlayerLocked(targetID)
	instance.Info.ExpectedPlayerCount = uint16(len(instance.players))
	if instance.Info.Attributes != nil {
		instance.Info.Attributes["ExpectedPlayerCount"] = strconv.Itoa(len(instance.players))
	}
	botIDs := make([]uint64, 0)
	for slot, bot := range instance.bots {
		if bot.OwnerUserID == uint64(targetID) {
			botIDs = append(botIDs, bot.UserID)
			delete(instance.bots, slot)
		}
	}
	instance.mu.Unlock()
	target.ReleaseGame(instance.ID)
	e.gameManager.mu.RLock()
	observer := e.gameManager.memberRemovalObserver
	e.gameManager.mu.RUnlock()
	if observer != nil {
		observer(instance.ID, uint64(targetID))
		for _, botID := range botIDs {
			observer(instance.ID, botID)
		}
	}
	err = e.kickPublisher.PublishCampaignKick(instance, partyID, targetID, memberIDs)
	if err != nil {
		return fmt.Errorf("kickPublish: %w", err)
	}
	return nil
}

func (e *Instance) castCampaignKickLocked(actorID int64, targetSlot *uint16, isYes bool, now time.Time) bool {
	ballot := &e.kickBallot
	if targetSlot != nil {
		if now.Before(ballot.nextStart) || *targetSlot == e.slots[actorID] {
			return false
		}
		targetID := int64(0)
		votes := make(map[int64]campaignKickVote, len(e.players))
		for memberID, slot := range e.slots {
			if slot == *targetSlot {
				targetID = memberID
				continue
			}
			votes[memberID] = kickEligible
		}
		if targetID == 0 {
			return false
		}
		deadline := now.Add(campaignKickDuration)
		*ballot = campaignKickBallot{targetID: targetID, targetSlot: *targetSlot,
			deadline: deadline, nextStart: deadline, votes: votes}
	} else {
		if ballot.targetID == 0 || !now.Before(ballot.deadline) || ballot.votes[actorID] != kickPrompted {
			return false
		}
		if !isYes {
			ballot.votes[actorID] = kickNo
			return false
		}
	}
	ballot.votes[actorID] = kickYes
	yesCount := 0
	for _, vote := range ballot.votes {
		if vote == kickYes {
			yesCount++
		}
	}
	return yesCount*2 > len(ballot.votes)
}

func (e *Instance) campaignKickPartyLocked(targetID int64) uint32 {
	targetParty := e.players[targetID].CurrentPlaygroupID()
	if targetParty == 0 {
		return 0
	}
	if e.Info.PlaygroupID != "" && e.Info.PlaygroupID != "0" {
		if e.Info.PlaygroupID == strconv.FormatUint(uint64(targetParty), 10) {
			return targetParty
		}
		return 0
	}
	// Restored games can lack a Blaze playgroup ID. A shared current party
	// with a surviving mission member establishes the applicable group.
	for memberID, member := range e.players {
		if memberID != targetID && member.CurrentPlaygroupID() == targetParty {
			return targetParty
		}
	}
	return 0
}
