package gameplay

import (
	"log"
	"time"
)

type waveGeometryFallback struct {
	checkCount    uint64
	lastSummaryAt time.Time
}

// The registry lock protects these session-owned counters. Report each noun's
// first fallback, then sparse cumulative summaries instead of every collision
// scan of every projectile against every candidate target.
func (e *gameplayPeerSession) logWaveGeometryFallback(
	logger *log.Logger, nounName string, projectileObjectID, targetObjectID uint32,
) {
	if logger == nil {
		return
	}
	if e.waveGeometryFallbacks == nil {
		e.waveGeometryFallbacks = make(map[string]*waveGeometryFallback)
	}
	fallback := e.waveGeometryFallbacks[nounName]
	if fallback == nil {
		fallback = &waveGeometryFallback{lastSummaryAt: time.Now()}
		e.waveGeometryFallbacks[nounName] = fallback
	}
	fallback.checkCount++
	if fallback.checkCount == 1 {
		logger.Printf("RakNet wave target geometry fallback projectile=%d target=%d noun=%q checks=1",
			projectileObjectID, targetObjectID, nounName)
		return
	}
	// Avoid even a clock query on the ordinary repeated-check path.
	if fallback.checkCount%1024 != 0 {
		return
	}
	now := time.Now()
	if now.Sub(fallback.lastSummaryAt) < time.Minute {
		return
	}
	fallback.lastSummaryAt = now
	logger.Printf("RakNet wave geometry fallback summary noun=%q checks=%d",
		nounName, fallback.checkCount)
}
