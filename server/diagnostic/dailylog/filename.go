package dailylog

import (
	"path/filepath"
	"strings"
	"time"
)

// FileDate recognizes daily logs and dated launcher logs migrated from the
// former single-file layout. It accepts either raw text or a compressed day.
func FileDate(name string) (time.Time, bool) {
	extension := filepath.Ext(name)
	if extension != ".log" && extension != ".txt" && extension != ".zip" {
		return time.Time{}, false
	}
	stem := strings.TrimSuffix(name, extension)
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
