package raknet

import (
	"bytes"
	"encoding/binary"
)

func isAcceptedAbility(packet []byte, syncStamp uint8) bool {
	return len(packet) == 57 && packet[0] == byte(ActionCommandResponse) &&
		packet[1] == syncStamp && packet[2] == byte(ActionResponseAccepted)
}

func AcceptedAbilityForSync(packets [][]byte, syncStamp uint8) (uint32, bool) {
	for _, packet := range packets {
		if isAcceptedAbility(packet, syncStamp) {
			return binary.LittleEndian.Uint32(packet[5:9]), true
		}
	}
	return 0, false
}

// Keep previously retained or scheduled responses immutable. The two
// build-103 message types carry the same absolute server-clock deadline.
func ApplyAbilityGlobalDeadline(packets [][]byte, syncStamp uint8, objectID, abilityID uint32, deadline uint64) {
	for index, packet := range packets {
		var offset int
		switch {
		case isAcceptedAbility(packet, syncStamp) && binary.LittleEndian.Uint32(packet[5:9]) == abilityID:
			offset = 41
		case len(packet) == 37 && packet[0] == byte(CooldownUpdate) &&
			binary.LittleEndian.Uint32(packet[1:5]) == objectID && binary.LittleEndian.Uint64(packet[5:13]) == uint64(abilityID):
			offset = 29
		default:
			continue
		}
		updated := bytes.Clone(packet)
		binary.LittleEndian.PutUint64(updated[offset:], deadline)
		packets[index] = updated
	}
}
