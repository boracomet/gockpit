//go:build !linux

package engine

import "os"

func openTTY(Window) (screen, keep *os.File, path string, err error) { return nil, nil, "", errLinux }

func sizeTTY(*os.File, Window) error { return errLinux }

func gone(error) bool { return false }
