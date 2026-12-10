package ui

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"time"

	"fyne.io/fyne/v2"
)

const windowHoldAfterRouteChange = 5 * time.Second

func (a *App) beginWindowHold() {
	a.holdMu.Lock()
	a.holdDepth++
	freeze := a.holdDepth == 1
	if freeze {
		a.restoreFocus = a.windowFocused
	}
	a.holdMu.Unlock()
	if freeze {
		a.freezeWindowForRouteChange()
	}
}

func (a *App) endWindowHold() {
	a.holdMu.Lock()
	if a.holdDepth > 0 {
		a.holdDepth--
	}
	done := a.holdDepth == 0
	a.holdMu.Unlock()
	a.holdWindow()
	if done {
		a.ensureWindowVisible()
	}
}

func (a *App) windowFrozen() bool {
	a.holdMu.Lock()
	defer a.holdMu.Unlock()
	return a.holdDepth > 0
}

func (a *App) freezeWindowForRouteChange() {
	if runtime.GOOS != "darwin" || a.win == nil {
		return
	}
	a.win.Hide()
}

func (a *App) holdWindow() {
	until := time.Now().Add(windowHoldAfterRouteChange)
	a.holdMu.Lock()
	if until.After(a.holdWindowUntil) {
		a.holdWindowUntil = until
	}
	a.holdMu.Unlock()
}

func (a *App) holdingWindow() bool {
	a.holdMu.Lock()
	defer a.holdMu.Unlock()
	return a.holdDepth > 0 || time.Now().Before(a.holdWindowUntil)
}

func (a *App) handleCloseIntercept() {
	if a.windowFrozen() || a.holdingWindow() {
		return
	}
	if a.win != nil {
		a.win.Hide()
	}
}

func (a *App) ensureWindowVisible() {
	if a.win == nil || a.windowFrozen() {
		return
	}
	a.win.Show()
	a.holdMu.Lock()
	steal := a.restoreFocus || a.windowFocused
	a.holdMu.Unlock()
	if steal {
		a.win.RequestFocus()
	}
}

func (a *App) uiDo(fn func()) {
	fyne.Do(func() {
		defer a.recoverUI("uiDo")
		fn()
	})
}

func (a *App) recoverUI(where string) {
	rec := recover()
	if rec == nil {
		return
	}
	fmt.Fprintf(os.Stderr, "tunnels ui panic in %s: %v\n%s\n", where, rec, debug.Stack())
}

func (a *App) reloadCurrent() {
	defer a.recoverUI("reloadCurrent")
	if a.content == nil {
		return
	}
	if a.reloading {
		return
	}
	a.reloading = true
	defer func() { a.reloading = false }()
	if a.refreshLivePage() {
		return
	}
	a.teardownPage()
	page := a.buildPage(a.current)
	for _, o := range a.content.Objects {
		if o != nil {
			o.Hide()
		}
	}
	a.content.RemoveAll()
	a.content.Add(page)
}
