// Package evidence retains bounded startup and transition diagnostics beyond
// the ordinary bug report's short log window.
package evidence

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const StartupLog = "last-startup.log"
const TransitionLog = "last-transition-failures.log"

type Recorder struct {
	mutex         sync.Mutex
	state         capture
	root          *os.Root
	flushRequests chan chan error
	stop          chan struct{}
	done          chan struct{}
	isClosing     bool
	lastError     error
}

func IsRetainedLog(name string) bool {
	return name == StartupLog || name == TransitionLog
}

// Done closes after the worker has finished all filesystem operations.
func (e *Recorder) Done() <-chan struct{} { return e.done }

func New(runtimePath string) (*Recorder, error) {
	directory := filepath.Join(runtimePath, "logs")
	err := os.MkdirAll(directory, 0o700)
	if err != nil {
		return nil, fmt.Errorf("evidenceDirectory: %w", err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fmt.Errorf("evidenceRoot: %w", err)
	}
	e := &Recorder{root: root, flushRequests: make(chan chan error, 16),
		stop: make(chan struct{}), done: make(chan struct{})}
	e.state.startedAt = time.Now().UTC()
	previous, readErr := readPreviousFailures(root)
	if readErr != nil {
		closeErr := root.Close()
		return nil, fmt.Errorf("evidencePrevious: %w", errors.Join(readErr, closeErr))
	}
	e.state.previousFailures = previous
	e.state.failureRevision = 1
	go e.run()
	return e, nil
}

// Write only updates bounded memory. Filesystem work never runs in the
// gameplay or transport caller that owns the source logger.
func (e *Recorder) Write(payload []byte) (int, error) {
	e.mutex.Lock()
	if !e.isClosing {
		e.state.observe(string(payload), time.Now().UTC())
	}
	e.mutex.Unlock()
	return len(payload), nil
}

func (e *Recorder) Flush(ctx context.Context) error {
	if ctx == nil {
		return errors.New("retained evidence flush context unavailable")
	}
	completion := make(chan error, 1)
	select {
	case e.flushRequests <- completion:
	case <-e.done:
		return e.completedError()
	case <-ctx.Done():
		return fmt.Errorf("evidenceQueue: %w", ctx.Err())
	}
	select {
	case err := <-completion:
		if err != nil {
			return fmt.Errorf("evidenceFlush: %w", err)
		}
		return nil
	case <-e.done:
		return e.completedError()
	case <-ctx.Done():
		return fmt.Errorf("evidenceWait: %w", ctx.Err())
	}
}

func (e *Recorder) persist(ctx context.Context) error {
	e.mutex.Lock()
	startup, failures, startupRevision, failureRevision := e.state.snapshot()
	e.mutex.Unlock()
	if startup != "" {
		err := writeSnapshot(ctx, e.root, StartupLog, startup)
		if err != nil {
			return fmt.Errorf("startupWrite: %w", err)
		}
		e.mutex.Lock()
		e.state.flushedStartupRevision = startupRevision
		e.mutex.Unlock()
	}
	if failures != "" {
		err := writeSnapshot(ctx, e.root, TransitionLog, failures)
		if err != nil {
			return fmt.Errorf("transitionWrite: %w", err)
		}
		e.mutex.Lock()
		e.state.flushedFailureRevision = failureRevision
		e.mutex.Unlock()
	}
	return nil
}

func (e *Recorder) run() {
	defer close(e.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			err := e.persist(ctx)
			cancel()
			e.recordError(err)
		case completion := <-e.flushRequests:
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			err := e.persist(ctx)
			cancel()
			completion <- err
			e.recordError(err)
		case <-e.stop:
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			err := e.persist(ctx)
			cancel()
			closeErr := e.root.Close()
			e.recordError(errors.Join(err, closeErr))
			return
		}
	}
}

func (e *Recorder) recordError(err error) {
	e.mutex.Lock()
	isRepeated := err != nil && e.lastError != nil && e.lastError.Error() == err.Error()
	e.lastError = err
	e.mutex.Unlock()
	if err == nil || isRepeated {
		return
	}
	count, writeErr := fmt.Fprintf(os.Stderr, "Retained diagnostic evidence failed: %v\n", err)
	if writeErr != nil || count == 0 {
		// Never recurse through the logger being observed.
		return
	}
}

func (e *Recorder) completedError() error {
	e.mutex.Lock()
	err := e.lastError
	e.mutex.Unlock()
	if err != nil {
		return fmt.Errorf("evidenceStopped: %w", err)
	}
	return nil
}

func (e *Recorder) Close() error {
	e.mutex.Lock()
	if !e.isClosing {
		e.isClosing = true
		close(e.stop)
	}
	e.mutex.Unlock()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-e.done:
		e.mutex.Lock()
		err := e.lastError
		e.mutex.Unlock()
		if err != nil {
			return fmt.Errorf("evidenceClose: %w", err)
		}
		return nil
	case <-timer.C:
		return errors.New("retained evidence shutdown timed out")
	}
}

func readPreviousFailures(root *os.Root) (string, error) {
	r, err := root.Open(TransitionLog)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("previousOpen: %w", err)
	}
	fi, statErr := r.Stat()
	if statErr != nil {
		closeErr := r.Close()
		return "", fmt.Errorf("previousStat: %w", errors.Join(statErr, closeErr))
	}
	if !fi.Mode().IsRegular() {
		closeErr := r.Close()
		return "", fmt.Errorf("previousType: %w", errors.Join(errors.New("retained failures are not a regular file"), closeErr))
	}
	offset := max(int64(0), fi.Size()-previousFailureLimit)
	payload, readErr := io.ReadAll(io.NewSectionReader(r, offset, previousFailureLimit))
	closeErr := r.Close()
	if readErr != nil || closeErr != nil {
		return "", fmt.Errorf("previousRead: %w", errors.Join(readErr, closeErr))
	}
	return string(payload), nil
}
