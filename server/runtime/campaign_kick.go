package runtime

import (
	"fmt"

	"github.com/darkspinnet/darkspin/server/blaze"
	"github.com/darkspinnet/darkspin/server/game"
)

type campaignKickPublisher struct {
	servers []*blaze.Server
}

func (e campaignKickPublisher) PublishCampaignKick(instance *game.Instance, partyID uint32, targetID int64, memberIDs []int64) error {
	err := blaze.PublishCampaignKick(e.servers, instance, partyID, targetID, memberIDs)
	if err != nil {
		return fmt.Errorf("blazeKick: %w", err)
	}
	return nil
}
