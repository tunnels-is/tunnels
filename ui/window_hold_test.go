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
	a.beginWindowHold()
	if !a.holdingWindow() {
		t.Fatal("beginWindowHold should suppress close")
	}
	if !a.windowFrozen() {
		t.Fatal("beginWindowHold should freeze the window")
	}
	a.endWindowHold()
	if !a.holdingWindow() {
		t.Fatal("trailing hold after endWindowHold should suppress close")
	}
	a.holdMu.Lock()
	a.holdWindowUntil = time.Now().Add(-time.Second)
	a.holdMu.Unlock()
	if a.holdingWindow() {
		t.Fatal("expired hold should not suppress close")
	}
}

func TestNestedWindowHold(t *testing.T) {
	a := &App{}
	a.beginWindowHold()
	a.beginWindowHold()
	a.endWindowHold()
	a.holdMu.Lock()
	a.holdWindowUntil = time.Time{}
	a.holdMu.Unlock()
	if !a.holdingWindow() {
		t.Fatal("nested hold should remain until matching end")
	}
	a.endWindowHold()
	a.holdMu.Lock()
	a.holdWindowUntil = time.Time{}
	a.holdMu.Unlock()
	if a.holdingWindow() {
		t.Fatal("released hold should not suppress close")
	}
}
