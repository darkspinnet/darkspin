package main

import (
	"log"
	"path/filepath"
	"syscall"
)

func clientLaunchProfilePath(path string) string {
	// Build 103 appends a localized hero title and resource key to the portrait path.
	const portraitSuffix = "\\AppData\\Roaming\\DarksporeData\\Creatures\\"
	const portraitNameBudget = 80
	original, err := syscall.UTF16FromString(path)
	if err != nil {
		log.Printf("Client profile path encoding failed: %v", err)
		return path
	}
	if len(original)+len(portraitSuffix)+portraitNameBudget <= syscall.MAX_PATH || !filepath.IsAbs(path) {
		return path
	}
	short := make([]uint16, len(original))
	length, err := syscall.GetShortPathName(&original[0], &short[0], uint32(len(short)))
	if err != nil {
		log.Printf("Client profile short path unavailable: %v", err)
		return path
	}
	if length == 0 || int(length) >= len(original)-1 {
		log.Printf("Client profile has no shorter alias, portrait paths may exceed MAX_PATH (profile length %d)", len(original)-1)
		return path
	}
	log.Printf("Client profile path shortened for editor portraits from %d to %d UTF-16 units", len(original)-1, length)
	return syscall.UTF16ToString(short[:length])
}
