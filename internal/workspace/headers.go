package workspace

import (
	"time"

	"github.com/itbm/bench/internal/config"
	"github.com/itbm/bench/internal/layout"
)

// This file has how much room Bench's own chrome takes: the density, which
// sizes the title bar, pane headers, tabs, and sub-tabs, and which panes
// have a header at all. Every pane has one, the "tabs" view's one pane
// too, so that its sub-tabs have a row of their own below the tabs. With
// pane_headers = "auto", a pane that shows one App window, with nothing to
// report, has none, so that the app's own title bar stands in for it,
// unless the pane is zoomed: its header says so, and shows every pane again
// when clicked.

const (
	// headerShowDelay is how long a pane without its header must have
	// something to report before the header comes back, so that a status
	// that comes and goes at once, as when an app resizes its own window,
	// doesn't move the window down and up again. A second window brings
	// it back at once, since its sub-tabs are needed.
	headerShowDelay = time.Second
	// headerHideDelay is how long a pane must show its one App window, with
	// nothing to report, before its header goes: the least time a header
	// stays once it has come back.
	headerHideDelay = 2 * time.Second
)

// headerKey names a displayed pane by its tab and its ID. Every tab's "tabs"
// view has a pane of the same ID (layout.CompactPaneID), and Bench's
// windows can show more than one such view at a time, so what one tab's
// pane decided mustn't pass to another's.
type headerKey struct {
	tab  *Tab
	pane string
}

// paneHeader is whether a pane goes without its header, under
// pane_headers = "auto", as last arranged.
type paneHeader struct {
	hidden bool
	// since is when the pane began to want the other way, or zero while it
	// wants what it has.
	since time.Time
}

// densityFor returns the density in use, standard or compact, for the
// density setting: auto is compact in the compact size class.
func densityFor(setting string, class layout.SizeClass) string {
	switch setting {
	case config.DensityStandard, config.DensityCompact:
		return setting
	}
	if class == layout.Compact {
		return config.DensityCompact
	}
	return config.DensityStandard
}

// densityLocked returns the density in use now in the main window.
func (e *Engine) densityLocked() string {
	return e.densityInLocked(nil)
}

// densityInLocked returns the density in use now in a window: the main
// window, for nil, or a display's window, by its size class.
func (e *Engine) densityInLocked(w *benchWin) string {
	return densityFor(e.cfg.Settings.Density, e.sizeClassInLocked(w))
}

// titleBarLocked returns the density of Bench's title bar. In the app, the
// window's native title bar, where the traffic lights sit, is made at
// launch (WindowStart), and the title bar keeps the density it had then
// until Bench opens again. Without one, as in the browser preview, it
// follows the density in use.
func (e *Engine) titleBarLocked() string {
	if e.titleBar != "" {
		return e.titleBar
	}
	return e.densityLocked()
}

// headerHeight returns how tall a pane header is in a density, in points.
func headerHeight(density string) float64 {
	if density == config.DensityCompact {
		return layout.CompactHeaderHeight
	}
	return layout.HeaderHeight
}

// soleAppLocked returns the App item a pane shows if it's the pane's only
// item and has a window, while pane_headers is auto and Bench can dock
// windows; otherwise nil. Only such a pane can go without its header: a web
// page or a terminal has no title bar of its own, and the sub-tabs of a
// pane with more items are needed.
func (e *Engine) soleAppLocked(n *layout.Node) *Item {
	if e.cfg.Settings.PaneHeaders != config.PaneHeadersAuto || !e.trusted || n == nil || len(n.Items) != 1 {
		return nil
	}
	it := e.model.Items[n.Items[0]]
	if it == nil || it.Kind != KindApp || it.WindowID == 0 {
		return nil
	}
	return it
}

// nothingToReportLocked reports whether an App item in a pane with frame
// has nothing to report, which its pane's header would say. A window that
// needs more room is judged against the body without a header, which is
// taller: one that didn't fit the body below the header may fit that,
// which docking it there tells. Only one that didn't fit a body as big
// says so.
func (e *Engine) nothingToReportLocked(it *Item, frame layout.Rect) bool {
	switch status, _ := e.statusOf(it); status {
	case StatusReady:
		return true
	case StatusNeedsRoom:
		return !e.win.NeedsRoom(it.WindowID, layout.Body(frame, 0))
	}
	return false
}

// headerHiddenLocked reports whether a displayed pane of tab t goes without
// its header, as last arranged. A pane that doesn't show one App window any
// more has its header straight away, before it's arranged again.
func (e *Engine) headerHiddenLocked(t *Tab, n *layout.Node) bool {
	st, ok := e.headers[headerKey{tab: t, pane: n.ID}]
	return ok && st.hidden && e.soleAppLocked(n) != nil
}

// updateHeadersLocked decides which of the displayed panes go without their
// header, under pane_headers = "auto", before the tabs that Bench's windows
// show are arranged, and reports whether any header has come or gone. A
// pane drawn for the first time since its tab was last shown gets what it
// wants at once, and so does a pane that doesn't show one App window.
// Otherwise a header comes back only once its pane has had something to
// report for headerShowDelay, and goes only once it has had nothing for
// headerHideDelay; a timer arranges the tab again then. The "tabs" view's
// pane counts as any other: it goes without its header when the whole tab
// is one App window.
func (e *Engine) updateHeadersLocked(ds ...display) bool {
	changed := false
	if e.cfg.Settings.PaneHeaders != config.PaneHeadersAuto {
		for _, st := range e.headers {
			changed = changed || st.hidden
		}
		clear(e.headers)
		return changed
	}
	now := e.clk.Now()
	var wait time.Duration
	type shownPane struct {
		key  headerKey
		geom paneGeom
	}
	var panes []shownPane
	drawn := map[headerKey]bool{}
	every := map[headerKey]bool{}
	for _, d := range ds {
		for _, g := range d.panes {
			k := headerKey{tab: d.tab, pane: g.node.ID}
			// A tab with a pane zoomed has every header.
			if d.zoomed {
				every[k] = true
				continue
			}
			panes = append(panes, shownPane{key: k, geom: g})
		}
	}
	for _, p := range panes {
		drawn[p.key] = true
		st, seen := e.headers[p.key]
		was := st.hidden
		it := e.soleAppLocked(p.geom.node)
		want := it != nil && e.nothingToReportLocked(it, p.geom.frame)
		switch {
		case !seen || it == nil:
			st = paneHeader{hidden: want}
		case want == st.hidden:
			st.since = time.Time{}
		default:
			if st.since.IsZero() {
				st.since = now
			}
			delay := headerShowDelay
			if want {
				delay = headerHideDelay
			}
			if left := st.since.Add(delay).Sub(now); left > 0 {
				if wait == 0 || left < wait {
					wait = left
				}
			} else {
				st = paneHeader{hidden: want}
			}
		}
		changed = changed || st.hidden != was
		e.headers[p.key] = st
	}
	// A tab that's shown again starts afresh.
	for k, st := range e.headers {
		if !drawn[k] {
			changed = changed || (every[k] && st.hidden)
			delete(e.headers, k)
		}
	}
	if wait > 0 {
		e.checkHeadersLocked(now.Add(wait))
	}
	return changed
}

// checkHeadersLocked arranges the current tab again at due, for its panes'
// headers to come or go then, unless it's due to sooner.
func (e *Engine) checkHeadersLocked(due time.Time) {
	if e.headerTimer != nil {
		if !e.headerDue.After(due) {
			return
		}
		e.headerTimer.Stop()
	}
	e.headerDue = due
	e.headerTimer = e.after(due.Sub(e.clk.Now()), func() {
		e.headerTimer = nil
		e.arrangeLocked(arrangeOpts{})
	})
}
