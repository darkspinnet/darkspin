//go:build !windows

package main

func clientLaunchProfilePath(path string) string {
	return path
}
