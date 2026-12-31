//go:build !linux

package crate

import "errors"

func Run([]string) error { return errors.New("crate: only on Linux") }
