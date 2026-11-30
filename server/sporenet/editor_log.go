package sporenet

import "log"

// SetEditorLogger records numeric editor transactions in the server log that
// bug archives already collect. It never records images, tokens or stat blobs.
func (e *UserManager) SetEditorLogger(logger *log.Logger) {
	e.mu.Lock()
	e.editorLogger = logger
	e.mu.Unlock()
}

type editorSaveDiagnostic struct {
	logger                    *log.Logger
	userID                    int64
	creatureID                uint32
	cost                      int32
	dnaBefore                 uint32
	dnaAfter                  uint32
	previousVersion           uint32
	currentVersion            uint32
	requestedVersion          uint32
	savedVersion              uint32
	outcome                   string
	isRepositorySaveAttempted bool
}

func (e *editorSaveDiagnostic) finish(saveErr *error) {
	if e.logger == nil {
		return
	}
	errorText := ""
	if *saveErr != nil {
		errorText = (*saveErr).Error()
	}
	e.logger.Printf("editor_save user_id=%d creature_id=%d outcome=%s cost=%d dna_delta=%d dna_before=%d dna_after=%d previous_version=%d current_version=%d requested_version=%d saved_version=%d is_repository_save_attempted=%t error=%q",
		e.userID, e.creatureID, e.outcome, e.cost, int64(e.dnaAfter)-int64(e.dnaBefore),
		e.dnaBefore, e.dnaAfter, e.previousVersion, e.currentVersion, e.requestedVersion, e.savedVersion,
		e.isRepositorySaveAttempted, errorText)
}
