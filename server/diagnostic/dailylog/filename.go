package dailylog

import (
	"path/filepath"
	"strings"
	"time"
)

// FileDate recognizes daily logs and dated launcher logs migrated from the
// former single-file layout, including numbered ZIP parts of either archive.
func FileDate(name string) (time.Time, bool) {
	extension := filepath.Ext(name)
	if extension != ".log" && extension != ".txt" && extension != ".zip" {
		return time.Time{}, false
	}
	stem := strings.TrimSuffix(name, extension)
	if extension == ".zip" {
		index := strings.LastIndex(stem, "-part-")
		if index >= 0 {
			part := stem[index+len("-part-"):]
			if len(part) < 3 {
				return time.Time{}, false
			}
			isPositive := false
			for _, digit := range part {
				if digit < '0' || digit > '9' {
					return time.Time{}, false
				}
				isPositive = isPositive || digit != '0'
			}
			if !isPositive {
				return time.Time{}, false
			}
			stem = stem[:index]
		}
	}
	if len(stem) > len(time.DateOnly) {
		const legacyPrefix = "-launcher-legacy-"
		suffix := stem[len(time.DateOnly):]
		if !strings.HasPrefix(suffix, legacyPrefix) {
			return time.Time{}, false
		}
		nonce := strings.TrimPrefix(suffix, legacyPrefix)
		if len(nonce) != 26 {
			return time.Time{}, false
		}
		for _, character := range nonce {
			if !(character >= 'A' && character <= 'Z' || character >= '2' && character <= '7') {
				return time.Time{}, false
			}
		}
		stem = stem[:len(time.DateOnly)]
	}
	date, err := time.Parse(time.DateOnly, stem)
	return date, err == nil && date.Format(time.DateOnly) == stem
}
