package blaze

import (
	"errors"

	"github.com/darkspinnet/darkspin/server/pvp"
)

// Build 103 assembles component errors as code<<16 | 0x0004. Common
// errors with the 0x4000 bit carry no component in the client lookup.
const (
	matchmakingAuthenticationRequired uint16 = 0x4004
	matchmakingEntryCriteriaFailed    uint16 = 0x006f
	matchmakingAlreadyQueued          uint16 = 0x0070
	matchmakingInvalidGroup           uint16 = 0x0097
	matchmakingPlayerNotInGroup       uint16 = 0x0098
	matchmakingInvalidCriteria        uint16 = 0x00c8
	matchmakingUserSessionMissing     uint16 = 0x00cd
	matchmakingInvalidGroupAction     uint16 = 0x01f7
)

type matchmakingRejection struct {
	code uint16
	err  error
}

func (e matchmakingRejection) Error() string { return e.err.Error() }
func (e matchmakingRejection) Unwrap() error { return e.err }

func matchmakingRejectionCode(err error) uint16 {
	var rejection matchmakingRejection
	switch {
	case errors.As(err, &rejection):
		return rejection.code
	case errors.Is(err, pvp.ErrMatchmakingAlreadyQueued):
		return matchmakingAlreadyQueued
	case errors.Is(err, pvp.ErrMatchmakingUnsupported), errors.Is(err, pvp.ErrMatchmakingInvalid):
		return matchmakingInvalidCriteria
	default:
		return ErrorSystem
	}
}
