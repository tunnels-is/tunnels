package ui

import (
	"testing"
	"time"
)

func TestHoldWindowSuppressesClose(t *testing.T) {
	a := &App{}
	if a.holdingWindow() {
		t.Fatal("empty hold should not be active")
	}
	a.holdWindow()
	if !a.holdingWindow() {
		t.Fatal("holdWindow should suppress close")
	}
	a.holdWindowUntil = time.Now().Add(-time.Second)
	if a.holdingWindow() {
		t.Fatal("expired hold should not suppress close")
	}
}
