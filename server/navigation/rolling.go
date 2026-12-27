package navigation

// RollingGround finds the closest floor within the mover's vertical reach.
// Using the previous height keeps the roll on its own level at overpasses.
func (e *Mesh) RollingGround(point Vec3, reach float32) (float32, bool) {
	if e == nil || e.terrain == nil {
		return point.Z, false
	}
	return e.terrain.rollingGround(point, reach)
}

func (e *terrainNode) rollingGround(point Vec3, reach float32) (float32, bool) {
	if point.X < e.minimum.X || point.X > e.maximum.X || point.Y < e.minimum.Y || point.Y > e.maximum.Y ||
		point.Z+reach < e.minimum.Z || point.Z-reach > e.maximum.Z {
		return point.Z, false
	}
	if e.left != nil {
		height, isFound := e.left.rollingGround(point, reach)
		if isFound {
			reach = terrainAbs(height - point.Z)
		}
		other, isCloser := e.right.rollingGround(point, reach)
		if isCloser {
			return other, true
		}
		return height, isFound
	}
	height, isFound := point.Z, false
	for _, triangle := range e.triangles {
		if terrainAbs(triangle.normal.Z) < 0.2 {
			continue
		}
		delta := dot(subtract(triangle.points[0], point), triangle.normal) / triangle.normal.Z
		if terrainAbs(delta) > reach {
			continue
		}
		projected := point
		projected.Z += delta
		if triangle.containsProjection(projected) {
			height, isFound, reach = projected.Z, true, terrainAbs(delta)
		}
	}
	return height, isFound
}
