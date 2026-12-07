package result

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/darkspinnet/darkspin/server/game"
)

const VoteDuration = 2*time.Minute + 30*time.Second

type VoteChoice uint8

const (
	VoteChoicePending VoteChoice = iota
	VoteChoiceContinue
	VoteChoiceCashOut
)

type Voter struct {
	UserID         uint64
	PeerGeneration uint64
	Slot           uint16
}

type VoteSnapshot struct {
	Epoch         uint64
	MemberCount   uint16
	ContinueCount uint16
	CashOutCount  uint16
	IsResolved    bool
}

type VoteOutcome struct {
	Choice      VoteChoice
	SquadID     uint32
	CashOutMask uint32
}

type voteMember struct {
	voter   Voter
	choice  VoteChoice
	squadID uint32
}

// VoteSession waits for every human's individual choice. On expiry only
// unanswered choices default to Cash Out.
type VoteSession struct {
	mu          sync.RWMutex
	epoch       uint64
	isResolved  bool
	cashOutMask uint32
	deadline    time.Time
	voters      map[uint64]voteMember
}

func NewVoteSession() *VoteSession {
	return &VoteSession{voters: make(map[uint64]voteMember)}
}

// RestoreVoter reserves one durable participant without treating an old
// process-local transport generation as current authority.
func (e *VoteSession) RestoreVoter(voter Voter) error {
	if e == nil {
		return errors.New("nil campaign result vote")
	}
	if voter.UserID == 0 || voter.Slot >= game.MaxGamePlayers {
		return errors.New("campaign result voter invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, isFound := e.voters[voter.UserID]; !isFound {
		e.voters[voter.UserID] = voteMember{voter: Voter{UserID: voter.UserID, Slot: voter.Slot}}
	}
	return nil
}

func (e *VoteSession) Join(voter Voter) error {
	if e == nil {
		return errors.New("nil campaign result vote")
	}
	if voter.UserID == 0 || voter.PeerGeneration == 0 || voter.Slot >= game.MaxGamePlayers {
		return errors.New("campaign result voter invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	current, isFound := e.voters[voter.UserID]
	if isFound && current.voter.PeerGeneration != 0 &&
		voter.PeerGeneration < current.voter.PeerGeneration {
		return fmt.Errorf(
			"campaign result voter generation stale: got %d, want >= %d",
			voter.PeerGeneration, current.voter.PeerGeneration,
		)
	}
	if isFound && voter.PeerGeneration == current.voter.PeerGeneration {
		return nil
	}
	current.voter = voter
	if e.isResolved && !isFound {
		current.choice = VoteChoiceCashOut
		e.cashOutMask |= uint32(1) << voter.Slot
	}
	e.voters[voter.UserID] = current
	return nil
}

func (e *VoteSession) Leave(voter Voter) bool {
	if e == nil || voter.UserID == 0 || voter.PeerGeneration == 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	current, isFound := e.voters[voter.UserID]
	if !isFound || current.voter.PeerGeneration != voter.PeerGeneration {
		return false
	}
	delete(e.voters, voter.UserID)
	e.resolve(time.Now())
	return true
}

func (e *VoteSession) Begin(epoch uint64) error {
	if e == nil {
		return errors.New("nil campaign result vote")
	}
	if epoch == 0 {
		return errors.New("campaign result vote epoch invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.epoch == epoch {
		return nil
	}
	if e.epoch != 0 {
		return errors.New("campaign result vote already begun")
	}
	e.epoch = epoch
	return nil
}

func (e *VoteSession) Cast(
	voter Voter, epoch uint64, choice VoteChoice, squadID uint32,
) (VoteSnapshot, bool) {
	if e == nil || epoch == 0 ||
		(choice != VoteChoiceContinue && choice != VoteChoiceCashOut) ||
		(choice == VoteChoiceContinue && squadID == 0) {
		return VoteSnapshot{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	current, isFound := e.voters[voter.UserID]
	if !isFound || current.voter.PeerGeneration != voter.PeerGeneration ||
		e.epoch != epoch {
		return e.snapshot(), false
	}
	now := time.Now()
	e.startCountdown(now)
	e.resolve(now)
	if e.isResolved || current.choice != VoteChoicePending {
		return e.snapshot(), false
	}
	current.choice = choice
	current.squadID = squadID
	e.voters[voter.UserID] = current
	e.resolve(now)
	return e.snapshot(), true
}

func (e *VoteSession) Snapshot() VoteSnapshot {
	if e == nil {
		return VoteSnapshot{}
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.snapshot()
}

func (e *VoteSession) Outcome(voter Voter, epoch uint64) (VoteOutcome, bool) {
	if e == nil || epoch == 0 {
		return VoteOutcome{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	current, isFound := e.voters[voter.UserID]
	if !isFound || current.voter.PeerGeneration != voter.PeerGeneration ||
		e.epoch != epoch {
		return VoteOutcome{}, false
	}
	e.resolve(time.Now())
	if !e.isResolved {
		return VoteOutcome{}, false
	}
	current = e.voters[voter.UserID]
	return VoteOutcome{Choice: current.choice, SquadID: current.squadID, CashOutMask: e.cashOutMask}, true
}

func (e *VoteSession) resolve(now time.Time) {
	if e.isResolved || e.epoch == 0 || len(e.voters) == 0 {
		return
	}
	isExpired := !e.deadline.IsZero() && !now.Before(e.deadline)
	if !isExpired {
		for _, current := range e.voters {
			if current.choice == VoteChoicePending {
				return
			}
		}
	}
	for userID, current := range e.voters {
		if current.choice == VoteChoicePending {
			current.choice = VoteChoiceCashOut
			e.voters[userID] = current
		}
		if current.choice == VoteChoiceCashOut {
			e.cashOutMask |= uint32(1) << current.voter.Slot
		}
	}
	e.isResolved = true
}

// Countdown starts with the first choice or voting-data request and shares
// the same deadline with every player.
func (e *VoteSession) Countdown(voter Voter, epoch uint64) (time.Duration, bool) {
	if e == nil || epoch == 0 {
		return 0, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	current, isFound := e.voters[voter.UserID]
	if !isFound || current.voter.PeerGeneration != voter.PeerGeneration ||
		e.epoch != epoch {
		return 0, false
	}
	now := time.Now()
	e.startCountdown(now)
	e.resolve(now)
	if e.isResolved {
		return 0, true
	}
	return e.deadline.Sub(now), true
}

func (e *VoteSession) startCountdown(now time.Time) {
	if e.deadline.IsZero() && !e.isResolved {
		e.deadline = now.Add(VoteDuration)
	}
}

func (e *VoteSession) snapshot() VoteSnapshot {
	snapshot := VoteSnapshot{
		Epoch:       e.epoch,
		MemberCount: uint16(len(e.voters)),
		IsResolved:  e.isResolved,
	}
	for _, current := range e.voters {
		switch current.choice {
		case VoteChoiceContinue:
			snapshot.ContinueCount++
		case VoteChoiceCashOut:
			snapshot.CashOutCount++
		}
	}
	return snapshot
}
