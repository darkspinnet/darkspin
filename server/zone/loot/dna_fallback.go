package loot

import (
	"errors"
	"math"
)

type DNAFallbackInput struct {
	Stage          uint32
	IsDestructible bool
	RandomDraw     float64
}

// FallbackDNAAmount is Dark Spin reward policy, separate from the recovered
// build-103 amount formula. Difficulty supplies a baseline, not a hard lower
// bound: negative variation can lower it, but the final reward is at least one.
// Call only when source challenge is unavailable or the native amount fails.
// Valid native rewards, including legitimate one-DNA rewards, pass unchanged.
// Reusing the native
// amount draw keeps this policy on the existing checkpointed loot stream.
func FallbackDNAAmount(req DNAFallbackInput) (uint32, error) {
	if req.Stage < 1 || req.Stage > 72 || req.RandomDraw < 0 || req.RandomDraw >= 1 ||
		math.IsNaN(req.RandomDraw) || math.IsInf(req.RandomDraw, 0) {
		return 0, errors.New("invalid DNA fallback input")
	}
	baseline := int64(req.Stage)
	if req.IsDestructible {
		baseline /= 2
	}
	variance := int64(10)
	if req.Stage >= 50 {
		variance = 20 + 5*int64((req.Stage-50)/10)
	}
	offset := int64(0)
	switch {
	case req.RandomDraw < 0.85:
		// 85%: uniformly choose the lower half, including the baseline.
		offset = -variance + min(variance, int64(req.RandomDraw/0.85*float64(variance+1)))
	case req.RandomDraw < 0.99:
		// 14%: a small positive bonus, from one through nine.
		offset = 1 + min(int64(8), int64((req.RandomDraw-0.85)/0.14*9))
	default:
		// 1%: a rare bonus from ten through the widened upper bound.
		offset = 10 + min(variance-10, int64((req.RandomDraw-0.99)/0.01*float64(variance-9)))
	}
	return uint32(max(int64(1), baseline+offset)), nil
}
