package test

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/internal/dnd"
	intdriver "fyne.io/fyne/v2/internal/driver"
)

// canvasFinder adapts a test canvas to the dnd.Canvas hit test interface.
type canvasFinder struct {
	c fyne.Canvas
}

func (f canvasFinder) FindObject(pos fyne.Position, match func(fyne.CanvasObject) bool) (fyne.CanvasObject, fyne.Position) {
	obj, p, _ := intdriver.FindObjectAtPositionMatching(pos, match, f.c.Overlays().Top(), f.c.Content())
	return obj, p
}

// DragAndDrop simulates the user dragging from one canvas position to another
// and releasing the pointer, as the desktop drivers do: the object under from
// receives MouseDown (if it is a desktop.Mouseable), the DragSource there is
// asked for content and, if it offers some, the content is dragged to the
// DropTarget at to. The source is told the outcome through DragFinished and
// MouseUp is sent to the object that received MouseDown.
//
// Since: 2.9
func DragAndDrop(c fyne.Canvas, from, to fyne.Position) {
	DragAndDropWithModifier(c, from, to, 0)
}

// DragAndDropWithModifier is like DragAndDrop, with the given modifier keys
// held while the content is dragged and dropped.
//
// Since: 2.9
func DragAndDropWithModifier(c fyne.Canvas, from, to fyne.Position, mods fyne.KeyModifier) {
	finder := canvasFinder{c}
	mouseObj, mousePos := finder.FindObject(from, func(o fyne.CanvasObject) bool {
		_, ok := o.(desktop.Mouseable)
		return ok
	})
	mouse, _ := mouseObj.(desktop.Mouseable)
	if mouse != nil {
		ev := &desktop.MouseEvent{Button: desktop.MouseButtonPrimary}
		ev.Position, ev.AbsolutePosition = mousePos, from
		mouse.MouseDown(ev)
	}
	mouseUp := func() {
		if mouse != nil {
			ev := &desktop.MouseEvent{Button: desktop.MouseButtonPrimary, Modifier: mods}
			ev.AbsolutePosition = to
			ev.Position = to.Subtract(from.Subtract(mousePos))
			mouse.MouseUp(ev)
		}
	}

	srcObj, srcPos := finder.FindObject(from, func(o fyne.CanvasObject) bool {
		_, ok := o.(fyne.DragSource)
		return ok
	})
	source, ok := srcObj.(fyne.DragSource)
	if !ok {
		mouseUp()
		return
	}

	ev := &fyne.DragEvent{Dragged: fyne.NewDelta(to.X-from.X, to.Y-from.Y)}
	ev.Position, ev.AbsolutePosition = srcPos, from
	content := source.DragStarted(ev)
	if content == nil {
		mouseUp()
		return
	}

	session := dnd.NewSession(content.AsData(), content.Actions)
	session.Move(finder, from, mods)
	session.Move(finder, to, mods)
	action, _ := session.Drop(finder, to, mods)
	mouseUp() // the drivers end the gesture before reporting the result
	source.DragFinished(action)
}

// Drop simulates content from another application being dragged onto the
// canvas and dropped at pos, as a copy. It runs the DragEntered/Dropped
// lifecycle and returns the performed action, fyne.DragNone when no
// DropTarget accepted the content.
//
// Since: 2.9
func Drop(c fyne.Canvas, pos fyne.Position, data fyne.DragData) fyne.DragAction {
	if data == nil {
		return fyne.DragNone
	}
	session := dnd.NewSession(data, fyne.DragCopy)
	session.Move(canvasFinder{c}, pos, 0)
	action, _ := session.Drop(canvasFinder{c}, pos, 0)
	return action
}

// DragOver simulates content from another application being dragged over the
// canvas, and away again, without dropping. It returns true when a DropTarget
// accepted the content at pos.
//
// Since: 2.9
func DragOver(c fyne.Canvas, pos fyne.Position, data fyne.DragData) bool {
	if data == nil {
		return false
	}
	session := dnd.NewSession(data, fyne.DragCopy)
	defer session.Leave()
	return session.Move(canvasFinder{c}, pos, 0) != fyne.DragNone
}
