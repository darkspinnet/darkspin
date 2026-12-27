package sqlite

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/darkspinnet/darkspin/content/dbpf"
)

const placementType = 0x2ae9952d
const convexType = 0x76e1259d

// Build 103 A2C1D9 selects placements by the physics key's group. Only
// referenced convex shapes participate, independently of visual markers.
func encodeScenery(ctx context.Context, pkg *dbpf.Reader, placements []dbpf.Entry, hulls map[navigationAssetKey]dbpf.Entry) ([]byte, error) {
	if len(placements) == 0 {
		return nil, nil
	}
	var payload []byte
	for _, entry := range placements {
		record, err := readDecodedResource(ctx, pkg, entry)
		if err != nil {
			return nil, fmt.Errorf("placementRead[%x]: %w", entry.Instance, err)
		}
		if len(record) < 18 || binary.BigEndian.Uint32(record) != 1 || binary.BigEndian.Uint32(record[8:]) != convexType {
			return nil, fmt.Errorf("placementHeader[%x]: invalid key", entry.Instance)
		}
		flags := binary.BigEndian.Uint16(record[16:])
		if !(flags == 14 && len(record) == 66 || flags == 15 && len(record) == 70) {
			return nil, fmt.Errorf("placementFormat[%x]: invalid transform", entry.Instance)
		}
		key := navigationAssetKey{instanceID: uint64(binary.BigEndian.Uint32(record[4:])), groupID: binary.BigEndian.Uint32(record[12:])}
		hull, isFound := hulls[key]
		if !isFound {
			return nil, fmt.Errorf("placementHull[%x]: missing %x", entry.Instance, key.instanceID)
		}
		data, err := readDecodedResource(ctx, pkg, hull)
		if err != nil {
			return nil, fmt.Errorf("hullRead[%x]: %w", key.instanceID, err)
		}
		payload, err = appendSceneryHull(payload, data, record[len(record)-48:])
		if err != nil {
			return nil, fmt.Errorf("hullEncode[%x]: %w", key.instanceID, err)
		}
	}
	compressed, err := compressContent(payload)
	if err != nil {
		return nil, fmt.Errorf("sceneryCompress: %w", err)
	}
	return compressed, nil
}

// A2C327 and A2C375 apply translation and rotation to the cooked shape.
// Applying the optional visual scale again changes the collision dimensions.
func appendSceneryHull(payload, data, pose []byte) ([]byte, error) {
	if len(data) < 68 || string(data[:8]) != "NXS\x01CVXM" || binary.LittleEndian.Uint32(data[8:]) != 3 ||
		string(data[28:36]) != "ICE\x01CVHL" || binary.LittleEndian.Uint32(data[36:]) != 5 {
		return nil, errors.New("invalid convex header")
	}
	count := int(binary.LittleEndian.Uint32(data[40:]))
	faces := int(binary.LittleEndian.Uint32(data[44:]))
	if count < 4 || count > 256 || faces < 4 || faces > 2*count-4 || len(data) < 68+12*count+3*faces {
		return nil, errors.New("invalid convex counts")
	}
	end := 64 + 12*count
	if binary.LittleEndian.Uint32(data[end:]) != uint32(count-1) {
		return nil, errors.New("invalid convex index width")
	}
	var transform [12]float32
	for i := range transform {
		transform[i] = math.Float32frombits(binary.BigEndian.Uint32(pose[i*4:]))
	}
	payload = binary.LittleEndian.AppendUint16(payload, uint16(count))
	payload = binary.LittleEndian.AppendUint16(payload, uint16(faces))
	for i := 64; i < end; i += 12 {
		x := math.Float32frombits(binary.LittleEndian.Uint32(data[i:]))
		y := math.Float32frombits(binary.LittleEndian.Uint32(data[i+4:]))
		z := math.Float32frombits(binary.LittleEndian.Uint32(data[i+8:]))
		for j := 0; j < 3; j++ {
			component := transform[9+j] + x*transform[j] + y*transform[3+j] + z*transform[6+j]
			payload = binary.LittleEndian.AppendUint32(payload, math.Float32bits(component))
		}
	}
	indexes := data[end+4 : end+4+3*faces]
	for _, index := range indexes {
		if int(index) >= count {
			return nil, errors.New("invalid convex index")
		}
	}
	return append(payload, indexes...), nil
}
