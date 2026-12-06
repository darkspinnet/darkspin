package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/darkspinnet/darkspin/server/diagnostic/zippart"
)

const maximumReportPartSize = zippart.MaximumSize

func segmentReportArchive(path string) ([]string, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("partsRoot: %w", err)
	}
	names, splitErr := zippart.Segment(context.Background(), root, filepath.Base(path))
	closeErr := root.Close()
	if splitErr != nil || closeErr != nil {
		return nil, fmt.Errorf("partsSegment: %w", errors.Join(splitErr, closeErr))
	}
	paths := make([]string, 0, len(names))
	for _, name := range names {
		paths = append(paths, filepath.Join(filepath.Dir(path), name))
	}
	return paths, nil
}
