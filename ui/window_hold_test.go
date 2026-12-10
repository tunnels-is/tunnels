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

func TestCloseInterceptDuringHoldDoesNotExtendOrShow(t *testing.T) {
	a := &App{}
	a.beginWindowHold()
	until := a.holdWindowUntil
	a.handleCloseIntercept()
	if a.holdWindowUntil != until {
		t.Fatal("close intercept must not extend the hold")
	}
	if !a.holdingWindow() {
		t.Fatal("hold should still be active")
	}
	a.endWindowHold()
	a.holdMu.Lock()
	a.holdWindowUntil = time.Time{}
	a.holdMu.Unlock()
	a.handleCloseIntercept()
}

func TestEnsureWindowVisibleDoesNotExtendHold(t *testing.T) {
	a := &App{}
	deadline := time.Now().Add(50 * time.Millisecond)
	a.holdMu.Lock()
	a.holdWindowUntil = deadline
	a.holdMu.Unlock()
	a.ensureWindowVisible()
	if !a.holdWindowUntil.Equal(deadline) {
		t.Fatal("ensureWindowVisible must not extend the hold")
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
