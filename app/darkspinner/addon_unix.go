//go:build !windows

package main

func addonRoots() (ModDirectory, error) {
	return browseAddonDirectory("/")
}
