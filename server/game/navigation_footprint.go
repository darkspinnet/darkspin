package game

import (
	"errors"
	"math"
	"strings"

	"github.com/darkspinnet/darkspin/server/util"
)

// NavigationFootprint preserves noun size-class geometry separately from
// physics footprints and placement collision boxes. ActorRadius also supplies
// native combat admission and hit-arc radii.
type NavigationFootprint struct {
	SizeClass uint32
	Extents   Vec3
	Minimum   Vec3
	Maximum   Vec3
}

// ProjectileCenterHeight follows build 103 GetCenterPoint (0x9d6d40).
func (e NavigationFootprint) ProjectileCenterHeight(scale, fallback float32) float32 {
	height := e.Maximum.Z
	if e.SizeClass != 0 {
		height = e.Extents.Z
	}
	center := height * scale * 0.5
	if e.SizeClass > 17 || !isNavigationScalar(center) || center <= 0 {
		return fallback
	}
	return center
}

// AuraDistance measures from a sphere trigger to the nearest point on the
// build 103 actor box. Unknown bodies retain the center-distance fallback.
func (e *NavigationFootprint) AuraDistance(center, position Vec3, scale float32) float32 {
	offset := center.Sub(position)
	if e == nil {
		return offset.Length()
	}
	lower, upper, isValid := e.ProjectileBounds(scale)
	if !isValid {
		return offset.Length()
	}
	nearest := Vec3{
		X: min(upper.X, max(lower.X, offset.X)),
		Y: min(upper.Y, max(lower.Y, offset.Y)),
		Z: min(upper.Z, max(lower.Z, offset.Z)),
	}
	return offset.Sub(nearest).Length()
}

// ProjectileBounds follows build 103's self-powered actor box (A29870).
// Preset actors stand on the origin. Custom nouns retain their authored offset.
func (e NavigationFootprint) ProjectileBounds(scale float32) (Vec3, Vec3, bool) {
	if !isNavigationScalar(scale) || scale <= 0 || e.SizeClass > 17 {
		return Vec3{}, Vec3{}, false
	}
	lower, upper := e.Minimum.Scale(scale), e.Maximum.Scale(scale)
	if e.SizeClass != 0 {
		halfWidth := e.Extents.X * scale * 0.5
		lower = Vec3{X: -halfWidth, Y: -halfWidth}
		upper = Vec3{X: halfWidth, Y: halfWidth, Z: e.Extents.Z * scale}
	}
	if !isNavigationScalar(lower.X) || !isNavigationScalar(lower.Y) || !isNavigationScalar(lower.Z) ||
		!isNavigationScalar(upper.X) || !isNavigationScalar(upper.Y) || !isNavigationScalar(upper.Z) ||
		lower.X >= upper.X || lower.Y >= upper.Y || lower.Z >= upper.Z {
		return Vec3{}, Vec3{}, false
	}
	return lower, upper, true
}

func (e NavigationFootprint) SpawnRadius() (float32, error) {
	if e.SizeClass > 17 {
		return 0, errors.New("unsupported navigation size class")
	}
	if e.SizeClass != 0 {
		if !isNavigationScalar(e.Extents.X) || e.Extents.X <= 0 {
			return 0, errors.New("navigation extents unavailable")
		}
		return e.Extents.X * 0.5, nil
	}
	if !isNavigationScalar(e.Minimum.X) || !isNavigationScalar(e.Minimum.Y) ||
		!isNavigationScalar(e.Maximum.X) || !isNavigationScalar(e.Maximum.Y) ||
		e.Minimum.X > e.Maximum.X || e.Minimum.Y > e.Maximum.Y {
		return 0, errors.New("invalid navigation bounds")
	}
	x := max(math.Abs(float64(e.Minimum.X)), math.Abs(float64(e.Maximum.X)))
	y := max(math.Abs(float64(e.Minimum.Y)), math.Abs(float64(e.Maximum.Y)))
	return float32(math.Sqrt(x*x + y*y)), nil
}

func (e NavigationFootprint) ActorRadius(scale float32) (float32, error) {
	if !isNavigationScalar(scale) || scale <= 0 {
		return 0, errors.New("invalid navigation scale")
	}
	if e.SizeClass > 17 {
		return 0, errors.New("unsupported navigation size class")
	}
	var radius float32
	if e.SizeClass != 0 {
		if !isNavigationScalar(e.Extents.X) || e.Extents.X <= 0 {
			return 0, errors.New("navigation extents unavailable")
		}
		x := float64(e.Extents.X)
		radius = float32(0.5 * float64(scale) * math.Sqrt(x*x+x*x))
	} else {
		if !isNavigationScalar(e.Minimum.X) || !isNavigationScalar(e.Minimum.Y) ||
			!isNavigationScalar(e.Maximum.X) || !isNavigationScalar(e.Maximum.Y) {
			return 0, errors.New("invalid navigation bounds")
		}
		x := max(math.Abs(float64(e.Minimum.X)), math.Abs(float64(e.Maximum.X)))
		y := max(math.Abs(float64(e.Minimum.Y)), math.Abs(float64(e.Maximum.Y)))
		radius = float32(float64(scale) * math.Sqrt(x*x+y*y))
	}
	if !isNavigationScalar(radius) {
		return 0, errors.New("navigation radius overflow")
	}
	return radius, nil
}

func (e CampaignDirector) NavigationFootprintForAsset(nounName string) (NavigationFootprint, bool) {
	stem := strings.TrimSuffix(strings.ToLower(nounName), ".noun")
	footprint, isFound := e.NounFootprintsByInstance[util.HashID(stem)]
	return footprint, isFound
}

func (e CampaignDirector) ActorFootprintForAsset(nounName string) *NavigationFootprint {
	footprint, isFound := e.NavigationFootprintForAsset(nounName)
	if !isFound {
		return nil
	}
	return &footprint
}

func isNavigationScalar(scalar float32) bool {
	return !math.IsNaN(float64(scalar)) && !math.IsInf(float64(scalar), 0)
}
