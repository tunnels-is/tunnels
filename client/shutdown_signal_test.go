package client

import "testing"

func TestShouldIgnoreShutdownSignalOnlyOnceWhileConnecting(t *testing.T) {
	IsConnecting.Store(false)
	ignoredConnectShutdownSignal.Store(false)
	t.Cleanup(func() {
		IsConnecting.Store(false)
		ignoredConnectShutdownSignal.Store(false)
	})

	if ShouldIgnoreShutdownSignal() {
		t.Fatal("idle process must not ignore SIGINT/SIGTERM")
	}

	IsConnecting.Store(true)
	if !ShouldIgnoreShutdownSignal() {
		t.Fatal("first signal during connect should be ignored")
	}
	if ShouldIgnoreShutdownSignal() {
		t.Fatal("second signal during connect should quit")
	}

	IsConnecting.Store(false)
	ignoredConnectShutdownSignal.Store(false)
	if ShouldIgnoreShutdownSignal() {
		t.Fatal("signal after connect should quit")
	}
}
