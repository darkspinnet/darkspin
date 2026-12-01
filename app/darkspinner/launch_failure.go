package main

import (
	"fmt"
	"os"
)

const fangSupportURL = "https://darkspin.net/support/fang/"

type fangLaunchError struct {
	cause error
}

func (e *fangLaunchError) Error() string {
	return e.cause.Error()
}

func (e *fangLaunchError) Unwrap() error {
	return e.cause
}

// Check again immediately before process creation: security software can remove
// the DLL after the launcher has restored its embedded copy.
func verifyFangForLaunch(path string) error {
	r, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("fangOpen: %w", &fangLaunchError{cause: err})
	}
	err = r.Close()
	if err != nil {
		return fmt.Errorf("fangClose: %w", &fangLaunchError{cause: err})
	}
	return nil
}
