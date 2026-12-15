package glfw

import "fyne.io/fyne/v2"

// dndBackend is the native drag and drop integration of a desktop platform,
// implemented in build-tagged files. Without one, drags run in-process only:
// between Fyne objects and windows, plus files dropped from other apps through
// GLFW's drop callback (Window.SetOnDropped).
type dndBackend interface {
	// supports reports whether this backend applies to the running session
	// (used to pick between X11 and Wayland in a combined build).
	supports() bool
	// attach registers the native window as a drop target. It is called once
	// the GLFW window exists; on error the window keeps GLFW's file drops.
	attach(w *window) error
	// detach is called before the GLFW window is destroyed.
	detach(w *window)
	// startDrag hands an outgoing drag to the OS. It is called from the mouse
	// move handler while the button is held. It returns false if the platform
	// cannot do it, then the in-process engine runs instead. The backend must
	// call gLDriver.finishDrag (on the main goroutine) once the drag ends.
	startDrag(w *window, drag *dragOut) bool
	// cancelDrag aborts a native drag. It returns false if it cannot.
	cancelDrag(drag *dragOut) bool
	// shutdown releases process wide resources when the driver terminates.
	shutdown()
}

// dragRouter is implemented by backends whose outgoing drags stay with the
// in-process engine, because GLFW keeps reporting the pointer (X11), and that
// can take them to the windows of other applications.
type dragRouter interface {
	// route maps a drag position, relative to src, to one of our windows and
	// the position within it. Over another application's window it reports
	// the drag to that window and returns nil.
	route(drag *dragOut, src *window, pos fyne.Position, mods fyne.KeyModifier) (*window, fyne.Position)
	// drop completes the drag over another application's window. It returns
	// false when there is none accepting it, otherwise it calls
	// gLDriver.finishDrag once that window has taken the data.
	drop(drag *dragOut) bool
	// end leaves any other application's window and releases the drag.
	end(drag *dragOut)
}

// dndBackends is populated by build-tagged init() functions in the native
// backend files.
var dndBackends []dndBackend

// activeDndBackend returns the backend for the current platform, or nil when
// only the in-process engine is available.
func activeDndBackend() dndBackend {
	for _, b := range dndBackends {
		if b.supports() {
			return b
		}
	}
	return nil
}

// attachDnd registers a newly created window with the drag and drop backend.
func (w *window) attachDnd() {
	b := activeDndBackend()
	if b == nil {
		return
	}
	if err := b.attach(w); err != nil {
		fyne.LogError("Native drag and drop is not available, only file drops are supported", err)
		return
	}
	w.dndAttached = true
}

// detachDnd unregisters a window that is about to be destroyed.
func (w *window) detachDnd() {
	w.driver.windowClosedDuringDrag(w)
	if !w.dndAttached {
		return
	}
	w.dndAttached = false
	if b := activeDndBackend(); b != nil {
		b.detach(w)
	}
}

// shutdownDnd releases backend resources when the driver terminates.
func shutdownDnd() {
	for _, b := range dndBackends {
		b.shutdown()
	}
}

// processAfterEvents runs the work queued by a backend for after the current
// batch of input events has been processed and drawn.
func (d *gLDriver) processAfterEvents() {
	for len(d.afterEvents) > 0 {
		f := d.afterEvents[0]
		d.afterEvents = d.afterEvents[1:]
		f()
	}
}
