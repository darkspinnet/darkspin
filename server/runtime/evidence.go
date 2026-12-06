package runtime

import (
	"context"
	"fmt"
	"log"

	"github.com/darkspinnet/darkspin/server/diagnostic/evidence"
	"github.com/darkspinnet/darkspin/server/instance"
)

func (s *Server) FlushDiagnosticEvidence(ctx context.Context) error {
	if s == nil || s.evidenceRecorder == nil {
		return nil
	}
	err := s.evidenceRecorder.Flush(ctx)
	if err != nil {
		return fmt.Errorf("diagnosticEvidenceFlush: %w", err)
	}
	return nil
}

// A timed-out disk write must not publish over a replacement server's files.
// Retain ownership until the old recorder actually finishes, without making
// shutdown wait indefinitely for a stalled filesystem.
func retainEvidenceLease(recorder *evidence.Recorder, lease *instance.Lease, logger *log.Logger) bool {
	if lease == nil {
		return false
	}
	select {
	case <-recorder.Done():
		return false
	default:
		go releaseEvidenceLease(recorder, lease, logger)
		return true
	}
}

func releaseEvidenceLease(recorder *evidence.Recorder, lease *instance.Lease, logger *log.Logger) {
	<-recorder.Done()
	err := lease.Close()
	if err != nil && logger != nil {
		logger.Printf("Retained evidence instance lease close failed: %v", err)
	}
}
