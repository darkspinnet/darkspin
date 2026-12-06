package zippart

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Use decimal MB and reserve room for ZIP headers and the central directory.
const MaximumSize = 25_000_000
const chunkSize = 24_000_000

const partInstructions = `Attach every numbered ZIP for this report.
Each ZIP opens independently. Extract all parts into the same directory.
Ordinary entries keep their original paths. Oversized entries are stored under
split-files/<original path>/part-000001, part-000002, ... . Concatenate those
chunks in numerical order as binary data to restore the original file exactly.
Chunks may split a line or UTF-8 character; no bytes have been discarded.
When present, report.json describes the complete report across all ZIPs.
Snapshot bundles contain the original snapshot ZIPs; restore any split ZIP
before opening it.
`

type partWriter struct {
	ctx       context.Context
	root      *os.Root
	modified  time.Time
	stem      string
	paths     []string
	buffer    bytes.Buffer
	archive   *zip.Writer
	estimated uint64
}

func (e *partWriter) start() error {
	e.buffer.Reset()
	e.archive = zip.NewWriter(&e.buffer)
	w, err := e.archive.Create("REPORT-PARTS.txt")
	if err != nil {
		return fmt.Errorf("instructionsCreate: %w", err)
	}
	_, err = io.WriteString(w, partInstructions)
	if err != nil {
		return fmt.Errorf("instructionsWrite: %w", err)
	}
	e.estimated = 65536
	return nil
}

func (e *partWriter) finish() (resultErr error) {
	err := e.ctx.Err()
	if err != nil {
		return fmt.Errorf("partContext: %w", err)
	}
	err = e.archive.Close()
	if err != nil {
		return fmt.Errorf("partClose: %w", err)
	}
	if e.buffer.Len() > MaximumSize {
		return errors.New("report part exceeds 25 MB")
	}
	path := fmt.Sprintf("%s-part-%03d.zip", e.stem, len(e.paths)+1)
	tempName := ".daily-log-" + e.stem + "-" + rand.Text() + ".tmp"
	w, err := e.root.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("partCreate: %w", err)
	}
	defer func() {
		removeErr := e.root.Remove(tempName)
		if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			resultErr = errors.Join(resultErr, fmt.Errorf("partTempRemove: %w", removeErr))
		}
	}()
	_, writeErr := e.buffer.WriteTo(w)
	if writeErr == nil {
		writeErr = w.Sync()
	}
	closeErr := w.Close()
	if writeErr != nil || closeErr != nil {
		return fmt.Errorf("partWrite: %w", errors.Join(writeErr, closeErr))
	}
	err = e.root.Chtimes(tempName, e.modified, e.modified)
	if err != nil {
		return fmt.Errorf("partTime: %w", err)
	}
	// Only completed, flushed archives become visible to diagnostic downloads.
	err = e.root.Link(tempName, path)
	if err != nil {
		return fmt.Errorf("partPublish: %w", err)
	}
	e.paths = append(e.paths, path)
	return nil
}

func (e *partWriter) add(entry *zip.File) error {
	// Copy preserves compressed data. Account conservatively for both headers,
	// ZIP64 extras, descriptor, and the end-of-directory record before writing.
	size := entry.CompressedSize64 + uint64(2*len(entry.Name)+2*len(entry.Extra)+len(entry.Comment)+256)
	if size > MaximumSize-65536 {
		return errors.New("report entry exceeds part capacity")
	}
	if e.estimated+size > MaximumSize {
		err := e.finish()
		if err != nil {
			return fmt.Errorf("partFinish: %w", err)
		}
		err = e.start()
		if err != nil {
			return fmt.Errorf("partStart: %w", err)
		}
	}
	err := e.archive.Copy(entry)
	if err != nil {
		return fmt.Errorf("entryCopy: %w", err)
	}
	e.estimated += size
	return nil
}

func (e *partWriter) split(entry *zip.File) (err error) {
	r, err := entry.Open()
	if err != nil {
		return fmt.Errorf("entryOpen: %w", err)
	}
	defer func() {
		closeErr := r.Close()
		if closeErr != nil {
			err = errors.Join(err, fmt.Errorf("entryClose: %w", closeErr))
		}
	}()
	payload := make([]byte, chunkSize)
	for index := 1; ; index++ {
		err = e.ctx.Err()
		if err != nil {
			return fmt.Errorf("chunkContext: %w", err)
		}
		count, readErr := io.ReadFull(r, payload)
		if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
			return fmt.Errorf("chunkRead: %w", readErr)
		}
		if count == 0 {
			return nil
		}
		var buffer bytes.Buffer
		archive := zip.NewWriter(&buffer)
		header := &zip.FileHeader{
			Name:   fmt.Sprintf("split-files/%s/part-%06d", entry.Name, index),
			Method: zip.Deflate,
		}
		header.SetModTime(entry.Modified)
		w, createErr := archive.CreateHeader(header)
		if createErr != nil {
			return fmt.Errorf("chunkCreate: %w", createErr)
		}
		_, writeErr := w.Write(payload[:count])
		closeErr := archive.Close()
		if writeErr != nil || closeErr != nil {
			return fmt.Errorf("chunkWrite: %w", errors.Join(writeErr, closeErr))
		}
		chunk, openErr := zip.NewReader(bytes.NewReader(buffer.Bytes()), int64(buffer.Len()))
		if openErr != nil {
			return fmt.Errorf("chunkOpen: %w", openErr)
		}
		addErr := e.add(chunk.File[0])
		if addErr != nil {
			return fmt.Errorf("chunkAdd: %w", addErr)
		}
		if readErr != nil {
			return nil
		}
	}
}

// Segment replaces an oversized ZIP with independently readable numbered ZIPs.
// The original survives every failure. Successful parts retain its modification
// time so splitting does not extend diagnostic retention.
func Segment(ctx context.Context, root *os.Root, path string) (paths []string, err error) {
	if root == nil || filepath.Base(path) != path || !filepath.IsLocal(path) {
		return nil, errors.New("archive filename invalid")
	}
	err = ctx.Err()
	if err != nil {
		return nil, fmt.Errorf("archiveContext: %w", err)
	}
	fi, err := root.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("archiveStat: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("archive is not a regular file")
	}
	if fi.Size() <= MaximumSize {
		return []string{path}, nil
	}
	source, err := root.Open(path)
	if err != nil {
		return nil, fmt.Errorf("archiveOpen: %w", err)
	}
	r, err := zip.NewReader(source, fi.Size())
	if err != nil {
		closeErr := source.Close()
		return nil, fmt.Errorf("archiveReader: %w", errors.Join(err, closeErr))
	}
	parts := partWriter{ctx: ctx, root: root, modified: fi.ModTime(), stem: strings.TrimSuffix(path, filepath.Ext(path))}
	defer func() {
		closeErr := source.Close()
		if closeErr != nil {
			err = errors.Join(err, fmt.Errorf("archiveClose: %w", closeErr))
		}
		if err == nil {
			err = removeSource(ctx, root, path, fi)
		}
		if err != nil {
			for _, partPath := range parts.paths {
				removeErr := root.Remove(partPath)
				if removeErr != nil {
					err = errors.Join(err, fmt.Errorf("partRemove: %w", removeErr))
				}
			}
		}
	}()
	err = parts.start()
	if err != nil {
		return nil, fmt.Errorf("partsStart: %w", err)
	}
	for _, entry := range r.File {
		err = ctx.Err()
		if err != nil {
			return nil, fmt.Errorf("entryContext: %w", err)
		}
		if entry.CompressedSize64 > chunkSize {
			err = parts.split(entry)
		} else {
			err = parts.add(entry)
		}
		if err != nil {
			return nil, fmt.Errorf("partsAdd: %w", err)
		}
	}
	err = parts.finish()
	if err != nil {
		return nil, fmt.Errorf("partsFinish: %w", err)
	}
	return parts.paths, nil
}

func removeSource(ctx context.Context, root *os.Root, path string, previous os.FileInfo) error {
	err := ctx.Err()
	if err != nil {
		return fmt.Errorf("removeContext: %w", err)
	}
	fi, err := root.Lstat(path)
	if err != nil {
		return fmt.Errorf("removeStat: %w", err)
	}
	if !fi.Mode().IsRegular() || !os.SameFile(previous, fi) ||
		previous.Size() != fi.Size() || !previous.ModTime().Equal(fi.ModTime()) {
		return errors.New("archive changed while splitting")
	}
	err = root.Remove(path)
	if err != nil {
		return fmt.Errorf("archiveRemove: %w", err)
	}
	return nil
}
