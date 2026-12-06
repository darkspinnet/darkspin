package evidence

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
)

func writeSnapshot(ctx context.Context, root *os.Root, name, contents string) (resultErr error) {
	err := ctx.Err()
	if err != nil {
		return fmt.Errorf("snapshotContext: %w", err)
	}
	temporary := ".evidence-" + rand.Text() + ".tmp"
	w, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("snapshotOpen: %w", err)
	}
	defer func() {
		removeErr := root.Remove(temporary)
		if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			resultErr = errors.Join(resultErr, fmt.Errorf("snapshotTempRemove: %w", removeErr))
		}
	}()
	count, writeErr := io.WriteString(w, contents)
	if writeErr == nil && count != len(contents) {
		writeErr = io.ErrShortWrite
	}
	syncErr := w.Sync()
	closeErr := w.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return fmt.Errorf("snapshotWrite: %w", errors.Join(writeErr, syncErr, closeErr))
	}
	fi, statErr := root.Lstat(name)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("snapshotStat: %w", statErr)
	}
	if statErr == nil && !fi.Mode().IsRegular() {
		return errors.New("retained evidence target is not a regular file")
	}
	err = ctx.Err()
	if err != nil {
		return fmt.Errorf("snapshotPublishContext: %w", err)
	}
	err = root.Rename(temporary, name)
	if err != nil {
		return fmt.Errorf("snapshotPublish: %w", err)
	}
	return nil
}
