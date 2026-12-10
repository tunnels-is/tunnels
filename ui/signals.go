//go:build unix

package ui

import (
	"os"
	"os/signal"
	"syscall"
	"time"

	"fyne.io/fyne/v2"
	"github.com/tunnels-is/tunnels/client"
)

func armGUISignalGuard(quit func()) {
	ch := make(chan os.Signal, 2)
	go func() {
		// Fyne's catchTerm also Notify's SIGINT/SIGTERM. Reset after it
		// starts so this process owns those two signals without ignoring
		// SIGILL/SIGTRAP/SIGQUIT.
		time.Sleep(400 * time.Millisecond)
		signal.Reset(syscall.SIGINT, syscall.SIGTERM)
		signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
		for range ch {
			if client.ShouldIgnoreShutdownSignal() {
				continue
			}
			if quit == nil {
				return
			}
			fyne.Do(quit)
		}
	}()
}
