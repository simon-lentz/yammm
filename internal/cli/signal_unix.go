//go:build unix

package cli

import (
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Raise ends the process by sig's default action, so a shell reads 128 plus the signal's number. It returns
// when the process outlives the signal by a second.
func Raise(sig os.Signal) {
	s, ok := sig.(syscall.Signal)
	if !ok {
		return
	}
	signal.Reset(s)
	_ = syscall.Kill(syscall.Getpid(), s)
	// Another thread can take the signal after kill returns, so an exit now could win.
	time.Sleep(time.Second)
}
