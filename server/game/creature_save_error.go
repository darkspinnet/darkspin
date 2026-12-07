package game

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/darkspinnet/darkspin/server/sporenet"
)

// The build-103 hero editor uses these IDs in locale table 0x5a3d6e70.
const (
	creatureSaveUnexpected      = 1
	creatureSaveResourceExists  = 14
	creatureSaveInsufficientDNA = 401
	creatureSaveInvalidParts    = 404
	creatureSaveInvalidSlots    = 405
	creatureSaveInvalidFlair    = 406
)

var errCreatureSaveImageExists = errors.New("creature save image already exists")

func creatureSaveErrorCode(err error) int {
	switch {
	case errors.Is(err, sporenet.ErrEditorFunds):
		return creatureSaveInsufficientDNA
	case errors.Is(err, sporenet.ErrPartNotFound), errors.Is(err, sporenet.ErrPartEquipped), errors.Is(err, sporenet.ErrPartLoadoutDuplicate):
		return creatureSaveInvalidParts
	case errors.Is(err, sporenet.ErrPartLoadoutLimit):
		return creatureSaveInvalidSlots
	case errors.Is(err, sporenet.ErrPartFlairLoadoutLimit):
		return creatureSaveInvalidFlair
	case errors.Is(err, errCreatureSaveImageExists):
		return creatureSaveResourceExists
	default:
		return creatureSaveUnexpected
	}
}

func writeCreatureSaveError(writer http.ResponseWriter, code int) {
	writeXML(writer, http.StatusOK, xmlNode("response",
		xmlText("stat", "error"), xmlText("code", strconv.Itoa(code)), xmlText("result", "0"),
	))
}
