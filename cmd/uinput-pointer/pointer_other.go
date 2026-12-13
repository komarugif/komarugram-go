// SPDX-License-Identifier: Unlicense OR MIT

//go:build !linux

package main

import (
	"errors"
	"time"
)

func run(string, int, int, time.Duration, []action) error {
	return errors.New("uinput is Linux's")
}
