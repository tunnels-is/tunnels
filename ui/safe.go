package ui

import (
	"fmt"
	"os"
	"runtime/debug"
	"time"

	"fyne.io/fyne/v2"
)

const windowHoldAfterRouteChange = 2 * time.Second

func (a *App) holdWindow() {
	until := time.Now().Add(windowHoldAfterRouteChange)
	if until.After(a.holdWindowUntil) {
		a.holdWindowUntil = until
	}
}

func (a *App) holdingWindow() bool {
	return time.Now().Before(a.holdWindowUntil)
}

func (a *App) ensureWindowVisible() {
	if a.win == nil {
		return
	}
	a.win.Show()
	a.holdWindow()
	go func() {
		time.Sleep(400 * time.Millisecond)
		a.uiDo(func() {
			if a.win != nil {
				a.win.Show()
			}
		})
	}()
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
