//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

func init() {
	modes["signal"] = signalMode
	modes["grace-call"] = graceCall
}

// graceCall waits to be asked to stop, as a plugin does that saves its work when
// it gets Ctrl-C, SIGTERM or SIGHUP. It then makes the call in --path= through the
// proxy and writes the proxy address and the status of the answer to the file in
// --out=, with 0 as the status when the call failed. The file in --marker= gets
// its process ID once it is ready for the signal.
func graceCall(options map[string]string) int {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)

	_ = os.WriteFile(options["--marker"], []byte(strconv.Itoa(os.Getpid())), 0o600)

	select {
	case <-stop:
	case <-time.After(time.Minute):
		return 3
	}

	status := 0
	if response, _, code := get(options["--path"]); code == 0 {
		status = response.StatusCode
	}

	_ = os.WriteFile(options["--out"], []byte(fmt.Sprintf("%s\n%d\n", os.Getenv("AUTH0_PLUGIN_DOMAIN"), status)), 0o600)

	return 0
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
