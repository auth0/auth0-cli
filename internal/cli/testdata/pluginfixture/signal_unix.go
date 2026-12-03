//go:build !windows

package main

import (
	"strconv"
	"syscall"
	"time"
)

func init() {
	modes["signal"] = signalMode
}

// signalMode ends the fixture plugin with the signal whose number is in
// --signal=, sent to its own process, so that the system and not the plugin says
// how it ended.
func signalMode(options map[string]string) int {
	number, err := strconv.Atoi(options["--signal"])
	if err != nil {
		return 2
	}

	if err := syscall.Kill(syscall.Getpid(), syscall.Signal(number)); err != nil {
		return 2
	}

	// The signal ends the process. Waiting here keeps the plugin from ending with a
	// code of its own before it arrives.
	time.Sleep(time.Minute)

	return 0
}
