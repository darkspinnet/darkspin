package gameplay

import (
	"encoding/binary"
	"math"

	"github.com/darkspinnet/darkspin/server/raknet"
	zoneprojection "github.com/darkspinnet/darkspin/server/zone/projection"
)

// A waiting health value is as old as its place in the queue. A hit that this
// player's own session computes goes out at once and can overtake it. The client
// applies the last value it receives (5399D0), so the health bar would rise
// again. These functions publish the value of the moment of delivery instead.

func (e gameplayPeerSession) currentHeroResource(resource zoneprojection.HeroResource) zoneprojection.HeroResource {
	if e.zone == nil || resource.HitPoint <= 0 {
		return resource
	}
	hero, isFound := e.zone.Hero().SnapshotByObjectID(resource.ObjectID)
	if !isFound || hero.CreatureIndex != resource.CreatureIndex {
		return resource
	}
	resource.HitPoint, resource.MaximumHitPoint = hero.HitPoint, hero.MaximumHitPoint
	resource.ManaPoint, resource.MaximumManaPoint = hero.ManaPoint, hero.MaximumManaPoint
	return resource
}

func (e gameplayPeerSession) refreshTeammateHealth(packets [][]byte) [][]byte {
	if e.zone == nil || e.zone.Hero() == nil {
		return packets
	}
	isCopied := false
	for index, packet := range packets {
		// Zero stays: it belongs to the death that is presented with it.
		const hitPointMask = 1
		if len(packet) < 10 || raknet.PacketID(packet[0]) != raknet.CombatantDataUpdate ||
			packet[5]&hitPointMask == 0 || math.Float32frombits(binary.LittleEndian.Uint32(packet[6:10])) <= 0 {
			continue
		}
		hero, isFound := e.zone.Hero().SnapshotByObjectID(binary.LittleEndian.Uint32(packet[1:5]))
		current := math.Float32bits(hero.HitPoint)
		if !isFound || hero.UserID == e.binding.UserID || binary.LittleEndian.Uint32(packet[6:10]) == current {
			continue
		}
		if !isCopied {
			packets = append([][]byte(nil), packets...)
			isCopied = true
		}
		packets[index] = append([]byte(nil), packet...)
		binary.LittleEndian.PutUint32(packets[index][6:10], current)
	}
	return packets
}
