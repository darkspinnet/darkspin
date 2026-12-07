package contentsqlite

import (
	"context"
	"fmt"

	contentstore "github.com/darkspinnet/darkspin/content/sqlite"
	"github.com/darkspinnet/darkspin/server/sim"
	zonecontent "github.com/darkspinnet/darkspin/server/zone/content"
)

func loadProjectileDefinitions(ctx context.Context, store *contentstore.Store) (map[uint32]zonecontent.ProjectileDefinition, error) {
	nouns, err := store.NounProjectileDefinitions(ctx)
	if err != nil {
		return nil, fmt.Errorf("projectileNouns: %w", err)
	}
	definitions := make(map[uint32]zonecontent.ProjectileDefinition, len(nouns))
	for instanceID, noun := range nouns {
		definitions[instanceID] = zonecontent.ProjectileDefinition{
			CreatureVolume: projectileVolume(noun.CreatureVolume), OtherVolume: projectileVolume(noun.OtherVolume),
			TargetType: zonecontent.ProjectileTargetType(noun.TargetType),
		}
	}
	return definitions, nil
}

func projectileVolume(volume *contentstore.NounProjectileVolume) sim.ProjectileVolume {
	if volume != nil {
		switch volume.Shape {
		case 0:
			return sim.ProjectileVolume{Kind: sim.ProjectileVolumeSphere, Radius: volume.SphereRadius}
		case 1:
			return sim.ProjectileVolume{Kind: sim.ProjectileVolumeBox, HalfExtent: sim.Position{
				X: volume.BoxDimension[0] * .5, Y: volume.BoxDimension[1] * .5, Z: volume.BoxDimension[2] * .5,
			}}
		}
	}
	return sim.ProjectileVolume{Kind: sim.ProjectileVolumeNone}
}
