package gameplay

import (
	"time"

	zonenpc "github.com/darkspinnet/darkspin/server/zone/npc"
)

func hasterBuffTarget(session *zonenpc.Session, actor zonenpc.Snapshot, at time.Time) (zonenpc.Snapshot, bool) {
	const hasterAllyRadius = 20
	if at.Before(actor.HasterBuffReadyAt()) {
		return zonenpc.Snapshot{}, false
	}
	return session.FirstUnhastedAlly(actor.Plan.ObjectID, hasterAllyRadius, at)
}
