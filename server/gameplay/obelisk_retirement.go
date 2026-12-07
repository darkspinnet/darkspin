package gameplay

import (
	"fmt"
	"time"

	"github.com/darkspinnet/darkspin/server/zone"
	objectraknet "github.com/darkspinnet/darkspin/server/zone/object/raknet103"
)

type campaignObeliskRetirement struct {
	runtime     campaignInteractionRuntime
	world       *zone.Zone
	markerID    uint32
	objectID    uint32
	isScheduled bool
}

func (e *campaignObeliskRetirement) schedule(delay time.Duration) {
	if e.runtime.timer == nil || e.world.Timeline() == nil {
		return
	}
	err := e.world.Timeline().Schedule(fmt.Sprintf("obelisk-delete:%d", e.objectID), delay, e.execute, e.runtime.timer.Schedule)
	if err != nil {
		if e.runtime.logger != nil {
			e.runtime.logger.Printf("Obelisk retirement falls back to the interaction schedule for object %d: %v", e.objectID, err)
		}
		return
	}
	e.isScheduled = true
}

func (e *campaignObeliskRetirement) execute() {
	packet, err := objectraknet.Delete([]uint32{e.objectID})
	if err != nil {
		if e.runtime.logger != nil {
			e.runtime.logger.Printf("Obelisk retirement could not encode object %d: %v", e.objectID, err)
		}
		return
	}
	e.runtime.registry.mutex.Lock()
	defer e.runtime.registry.mutex.Unlock()
	if !e.world.Script().RetireObelisk(e.objectID) {
		return
	}
	e.world.Navigation().DisableObstacle(e.markerID)
	for sessionKey, member := range e.runtime.registry.sessions {
		if member.zone != e.world || !member.stage.IsDungeon() || !member.dungeonSetup.IsCommitted() || member.isRejoinPending {
			continue
		}
		queueErr := member.queueCampaignPresentation([][]byte{packet})
		if queueErr != nil && e.runtime.logger != nil {
			e.runtime.logger.Printf("Obelisk retirement delivery retained for object %d: %v", e.objectID, queueErr)
		}
		e.runtime.registry.sessions[sessionKey] = member
	}
}
