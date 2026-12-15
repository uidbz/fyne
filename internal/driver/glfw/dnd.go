package glfw

import (
	"runtime"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/internal/build"
	"fyne.io/fyne/v2/internal/dnd"
	"fyne.io/fyne/v2/internal/goos"
	"fyne.io/fyne/v2/internal/scale"
)

// dndCanvas adapts a window's canvas to the dnd.Canvas hit-test interface.
type dndCanvas struct {
	w *window
}

func (c dndCanvas) FindObject(pos fyne.Position, match func(fyne.CanvasObject) bool) (fyne.CanvasObject, fyne.Position) {
	obj, p, _ := c.w.findObjectAtPositionMatching(c.w.canvas, pos, match)
	return obj, p
}

// dragMode describes who drives an outgoing drag.
type dragMode int

const (
	// dragInProcess means Fyne follows the pointer and routes the drag between
	// its own windows. The release is reported by GLFW as usual.
	dragInProcess dragMode = iota
	// dragNative means the operating system owns the pointer (Wayland, Windows
	// and macOS). It reports the result through finishDrag and the button
	// release is not seen by GLFW.
	dragNative
)

// dragOut is the drag and drop operation started by one of our windows.
// There is at most one per process, stored on the driver.
type dragOut struct {
	src     *window
	source  fyne.DragSource
	content *fyne.DragContent
	data    fyne.DragData
	allowed fyne.DragAction
	mode    dragMode
	button  desktop.MouseButton // the button that started the drag

	over    *window // in-process: the window running a dndIn session for this drag
	preview *dragPreview
	dropped bool // dropped onto another application, waiting for it to take the data

	router dragRouter // takes an in-process drag to other applications, if available
}

// tryStartDrag asks the DragSource under the press position for content and,
// if it offers some, starts a drag and drop operation. It returns false when
// the source declined, so the caller continues with the Draggable flow.
func (w *window) tryStartDrag(src fyne.DragSource, ev *fyne.DragEvent) bool {
	content := src.DragStarted(ev)
	if content == nil {
		return false
	}

	d := w.driver
	if d.drag != nil { // should not happen: one pointer, one drag
		d.cancelDrag()
	}

	allowed := content.Actions
	if allowed == fyne.DragNone {
		allowed = fyne.DragCopy
	}
	drag := &dragOut{
		src: w, source: src, content: content, data: content.AsData(), allowed: allowed,
		button: desktop.MouseButtonPrimary,
	}
	d.drag = drag

	w.mouseOut() // hover feedback is replaced by drop target feedback
	if b := activeDndBackend(); b != nil && w.dndAttached && b.startDrag(w, drag) {
		drag.mode = dragNative
		return true
	}

	drag.mode = dragInProcess
	if r, ok := activeDndBackend().(dragRouter); ok && w.dndAttached {
		drag.router = r
	}
	drag.preview = newDragPreview(content)
	d.dragMoved(w, ev.AbsolutePosition, d.currentKeyModifiers)
	return true
}

// dragMoved routes an in-process drag to the window under the pointer.
// pos is relative to the source window's canvas.
func (d *gLDriver) dragMoved(src *window, pos fyne.Position, mods fyne.KeyModifier) {
	drag := d.drag
	if drag == nil || drag.mode != dragInProcess || drag.dropped {
		return
	}

	target, local := drag.route(src, pos, mods)
	if target != drag.over {
		if drag.over != nil {
			drag.over.dndLeave()
		}
		drag.over = target
		if target != nil {
			target.dndIn = dnd.NewSession(drag.data, drag.allowed)
		}
	}

	if target == nil {
		drag.preview.show(nil, fyne.Position{})
		return
	}
	target.dndUpdate(local, mods)
	drag.preview.show(target, local)
}

// dragDropped completes an in-process drag where the pointer was released.
func (d *gLDriver) dragDropped(src *window, pos fyne.Position, mods fyne.KeyModifier) {
	drag := d.drag
	if drag == nil || drag.mode != dragInProcess || drag.dropped {
		return
	}

	action := fyne.DragNone
	if target, local := drag.route(src, pos, mods); target != nil {
		if target != drag.over {
			d.dragMoved(src, pos, mods)
		}
		action, _ = target.dndDrop(local, mods)
	} else {
		if drag.over != nil {
			drag.over.dndLeave()
		}
		if drag.router != nil && drag.router.drop(drag) {
			drag.over = nil
			drag.dropped = true
			drag.preview.show(nil, fyne.Position{})
			return // the other application reports the result
		}
	}
	drag.over = nil
	d.finishDrag(action)
}

// route finds the window under an in-process drag, which may also be the
// window of another application if the backend supports it.
func (drag *dragOut) route(src *window, pos fyne.Position, mods fyne.KeyModifier) (*window, fyne.Position) {
	if drag.router != nil {
		return drag.router.route(drag, src, pos, mods)
	}
	return src.routeDndTarget(pos)
}

// cancelDrag aborts the current drag (Escape key, or its window closed).
func (d *gLDriver) cancelDrag() {
	drag := d.drag
	if drag == nil {
		return
	}
	if drag.mode == dragNative {
		if b := activeDndBackend(); b != nil && b.cancelDrag(drag) {
			return // the backend reports the end through finishDrag
		}
	}

	if drag.over != nil {
		drag.over.dndLeave()
		drag.over = nil
	}
	d.finishDrag(fyne.DragNone)
}

// finishDrag ends the current drag, notifying the source of the action the
// target performed and restoring the pointer state of the source window.
func (d *gLDriver) finishDrag(action fyne.DragAction) {
	drag := d.drag
	if drag == nil {
		return
	}
	d.drag = nil
	drag.preview.show(nil, fyne.Position{})
	if drag.router != nil {
		drag.router.end(drag)
	}

	w := drag.src
	if drag.mode == dragNative {
		// the OS swallowed the button release, GLFW never reported it
		w.mouseButton &^= drag.button
	}
	w.mouseDragStarted = false
	w.mousePressed = nil
	if m := w.mouseDowned; m != nil {
		w.mouseDowned = nil
		mev := &desktop.MouseEvent{Button: drag.button, Modifier: d.currentKeyModifiers}
		mev.AbsolutePosition = w.mousePos
		mev.Position = w.mousePos.Subtract(w.mouseDownedOffset)
		m.MouseUp(mev)
	}

	drag.source.DragFinished(action)
}

// routeDndTarget maps a position in this window's canvas coordinates to the
// window (and canvas position within it) under that point. Other windows can
// only be found where the windowing system reports window positions, so on
// Wayland and the web a drag stays within its window unless the OS drives it.
func (w *window) routeDndTarget(pos fyne.Position) (*window, fyne.Position) {
	size := w.canvas.Size()
	if pos.X >= 0 && pos.Y >= 0 && pos.X < size.Width && pos.Y < size.Height {
		return w, pos
	}

	if build.IsWayland || runtime.GOOS == goos.JavaScript {
		return nil, fyne.Position{}
	}

	gx := w.xpos + scale.ToScreenCoordinate(w.canvas, pos.X)
	gy := w.ypos + scale.ToScreenCoordinate(w.canvas, pos.Y)
	for _, other := range w.driver.AllWindows() {
		win, ok := other.(*window)
		if !ok || win == w || !win.visible || win.viewport == nil {
			continue
		}
		if gx >= win.xpos && gx < win.xpos+win.width && gy >= win.ypos && gy < win.ypos+win.height {
			return win, fyne.NewPos(scale.ToFyneCoordinate(win.canvas, gx-win.xpos),
				scale.ToFyneCoordinate(win.canvas, gy-win.ypos))
		}
	}
	return nil, fyne.Position{}
}

// -- drags over a window, from our own windows or (via a backend) other apps --

// dndEnter starts a drag over this window, offering the given data with the
// actions the source allows and the one it asks for (fyne.DragNone if it does
// not say). It returns the action the window accepts, fyne.DragNone means the
// drag would be rejected here.
func (w *window) dndEnter(pos fyne.Position, data fyne.DragData, allowed, requested fyne.DragAction, mods fyne.KeyModifier) fyne.DragAction {
	if w.dndIn != nil {
		w.dndIn.Leave()
	}
	w.dndIn = dnd.NewSession(data, allowed)
	w.dndIn.SetRequested(requested)
	return w.dndUpdate(pos, mods)
}

// dndUpdate follows a drag moving over this window and returns the accepted action.
func (w *window) dndUpdate(pos fyne.Position, mods fyne.KeyModifier) fyne.DragAction {
	s := w.dndIn
	if s == nil {
		return fyne.DragNone
	}

	w.dndPos = pos
	action := s.Move(dndCanvas{w: w}, pos, mods)
	if action == fyne.DragNone && w.acceptsLegacyDrop(s.Data()) {
		action = legacyDropAction(s.Allowed())
	}
	return action
}

// legacyDropAction is the action used when Window.SetOnDropped receives URIs
// that no DropTarget accepted. The callback cannot remove the source file,
// so it never asks for a move.
func legacyDropAction(allowed fyne.DragAction) fyne.DragAction {
	switch {
	case allowed&fyne.DragCopy != 0:
		return fyne.DragCopy
	case allowed&fyne.DragLink != 0:
		return fyne.DragLink
	}
	return fyne.DragNone
}

// dndLeave ends a drag over this window without a drop.
func (w *window) dndLeave() {
	if w.dndIn != nil {
		w.dndIn.Leave()
		w.dndIn = nil
	}
}

// dndDrop completes a drag over this window. If no DropTarget handled it and
// URIs were offered, the legacy Window.SetOnDropped callback runs.
func (w *window) dndDrop(pos fyne.Position, mods fyne.KeyModifier) (fyne.DragAction, bool) {
	s := w.dndIn
	if s == nil {
		return fyne.DragNone, false
	}
	w.dndIn = nil

	action, handled := s.Drop(dndCanvas{w: w}, pos, mods)
	if handled || !w.acceptsLegacyDrop(s.Data()) {
		return action, handled
	}

	uris := s.Data().URIs()
	legacy := legacyDropAction(s.Allowed())
	if len(uris) == 0 || legacy == fyne.DragNone {
		return fyne.DragNone, false
	}
	w.onDropped(pos, uris)
	return legacy, true
}

func (w *window) acceptsLegacyDrop(data fyne.DragData) bool {
	if w.onDropped == nil || data == nil {
		return false
	}
	for _, t := range data.Types() {
		if t == fyne.MimeTypeURIList {
			return true
		}
	}
	return false
}

// ownDragData returns the content of the native drag started by this process,
// if the offered types identify one. Drops onto our own windows then use the
// content directly rather than transferring it through the OS.
func (d *gLDriver) ownDragData(types []string) (fyne.DragData, fyne.DragAction) {
	if d.drag == nil || d.drag.mode != dragNative || !dnd.IsOwnDrag(types) {
		return nil, fyne.DragNone
	}
	return d.drag.data, d.drag.allowed
}

// windowClosedDuringDrag ends any drag involving a window that is being destroyed.
func (d *gLDriver) windowClosedDuringDrag(w *window) {
	w.dndIn = nil
	drag := d.drag
	if drag == nil {
		return
	}
	if drag.over == w {
		drag.over = nil
	}
	if drag.preview != nil && drag.preview.on == w {
		drag.preview.on = nil
	}
	if drag.src == w {
		d.cancelDrag()
	}
}

// nativeTypes lists the MIME types a native backend offers for an outgoing
// drag: the content types and the private session type for own-drag detection.
func nativeTypes(drag *dragOut) []string {
	return append(drag.data.Types(), dnd.SessionType())
}
