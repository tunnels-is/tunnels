//go:build unix

package ui

import (
	"os"
	"os/signal"
	"syscall"
	"time"
)

func armGUISignalGuard() {
	ch := make(chan os.Signal, 16)
	signal.Notify(ch,
		syscall.SIGHUP,
		syscall.SIGINT,
		syscall.SIGTERM,
		syscall.SIGQUIT,
		syscall.SIGILL,
		syscall.SIGPIPE,
		syscall.SIGUSR1,
		syscall.SIGUSR2,
		syscall.SIGTRAP,
	)
	go func() {
		for sig := range ch {
			logUI("blocked signal %s", sig)
		}
	}()
	go func() {
		time.Sleep(400 * time.Millisecond)
		signal.Ignore(
			syscall.SIGHUP,
			syscall.SIGINT,
			syscall.SIGTERM,
			syscall.SIGQUIT,
			syscall.SIGILL,
			syscall.SIGPIPE,
			syscall.SIGUSR1,
			syscall.SIGUSR2,
			syscall.SIGTRAP,
		)
		logUI("background signals ignored")
	}()
}
