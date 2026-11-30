//go:build !windows

package main

import "os"

func replaceFileAtomic(source, target string) error {
	return os.Rename(source, target)
}
