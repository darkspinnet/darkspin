package raknet

import "context"

// peerLock is a mutual exclusion lock whose waiters can be canceled. A release
// hands the lock directly to the longest waiter, so a caller that only uses
// TryLock (the repeated world poll, the resend sweep) can never reclaim it
// ahead of player input that is already waiting. The zero value is unusable.
type peerLock struct {
	slot chan struct{}
}

func newPeerLock() peerLock {
	return peerLock{slot: make(chan struct{}, 1)}
}

func (e peerLock) TryLock() bool {
	select {
	case e.slot <- struct{}{}:
		return true
	default:
		return false
	}
}

// wait blocks until the lock is acquired or either context ends.
func (e peerLock) wait(ctx context.Context, groupContext context.Context) bool {
	if e.TryLock() {
		return true
	}
	select {
	case e.slot <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	case <-groupContext.Done():
		return false
	}
}

func (e peerLock) Unlock() {
	select {
	case <-e.slot:
	default:
		panic("raknet: unlock of unlocked peer lock")
	}
}
