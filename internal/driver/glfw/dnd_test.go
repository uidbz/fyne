//go:build !no_glfw && !mobile

package glfw

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/internal/dnd"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/go-gl/glfw/v3.4/glfw"
	"github.com/stretchr/testify/assert"
)

type dropTargetObject struct {
	*canvas.Rectangle
	accept  bool
	entered []*fyne.DropEvent
	moved   []*fyne.DropEvent
	exited  int
	dropped []*fyne.DropEvent
}

func newDropTarget(accept bool) *dropTargetObject {
	r := canvas.NewRectangle(color.White)
	r.SetMinSize(fyne.NewSize(100, 100))
	return &dropTargetObject{Rectangle: r, accept: accept}
}

func (t *dropTargetObject) DragEntered(ev *fyne.DropEvent) bool {
	t.entered = append(t.entered, ev)
	return t.accept
}

func (t *dropTargetObject) DragMoved(ev *fyne.DropEvent) { t.moved = append(t.moved, ev) }
func (t *dropTargetObject) DragExited()                  { t.exited++ }
func (t *dropTargetObject) Dropped(ev *fyne.DropEvent)   { t.dropped = append(t.dropped, ev) }

// dragSourceObject is a DragSource that is also Mouseable and Draggable, like
// a text widget, so the interaction with the other pointer events is visible.
type dragSourceObject struct {
	*canvas.Rectangle
	mouseable
	draggable
	tappable
	content  *fyne.DragContent
	started  int
	finished []fyne.DragAction
}

func newDragSource(content *fyne.DragContent) *dragSourceObject {
	r := canvas.NewRectangle(color.White)
	r.SetMinSize(fyne.NewSize(100, 100))
	return &dragSourceObject{Rectangle: r, content: content}
}

func (s *dragSourceObject) DragStarted(*fyne.DragEvent) *fyne.DragContent {
	s.started++
	return s.content
}

func (s *dragSourceObject) DragFinished(a fyne.DragAction) {
	s.finished = append(s.finished, a)
}

// sourceAndTarget lays out a source on the left and a target on the right.
func sourceAndTarget(t *testing.T, content *fyne.DragContent, accept bool) (*safeWindow, *dragSourceObject, *dropTargetObject) {
	t.Helper()
	w := createWindow("Test")
	source := newDragSource(content)
	target := newDropTarget(accept)
	w.SetContent(container.NewGridWithColumns(2, source, target))
	w.Resize(fyne.NewSize(300, 150))
	return w, source, target
}

// startDrag presses on the source and moves over the drag threshold.
func startDrag(w *safeWindow) {
	w.moveMouse(50, 50)
	w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Press, 0)
	w.moveMouse(60, 50)
}

func TestWindow_DragSource_TakesPrecedenceOverDraggable(t *testing.T) {
	w, source, _ := sourceAndTarget(t, &fyne.DragContent{Text: "hello"}, true)

	runOnMain(func() {
		startDrag(w)
		assert.NotNil(t, d.drag, "a drag and drop started")
		assert.Nil(t, w.mouseDragged, "Draggable did not take over")
		w.moveMouse(70, 50)
		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Release, 0)
		assert.Nil(t, d.drag)
	})

	assert.Equal(t, 1, source.started)
	assert.Nil(t, source.popDragEvent(), "Dragged was never called")
	assert.Nil(t, source.popDragEndEvent(), "DragEnd was never called")
	assert.Equal(t, []fyne.DragAction{fyne.DragNone}, source.finished, "dropped on the source itself, which is no target")
}

func TestWindow_DragSource_NilFallsBackToDraggable(t *testing.T) {
	w, source, _ := sourceAndTarget(t, nil, true)

	runOnMain(func() {
		startDrag(w)
		w.moveMouse(70, 50)
		w.moveMouse(80, 50)
		assert.Nil(t, d.drag)
		assert.NotNil(t, w.mouseDragged, "the Draggable flow ran")
		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Release, 0)
	})

	assert.Equal(t, 1, source.started, "DragStarted is asked once per gesture")
	assert.NotNil(t, source.popDragEvent())
	assert.Empty(t, source.finished)
}

func TestWindow_DragSource_InProcessDrop(t *testing.T) {
	w, source, target := sourceAndTarget(t, &fyne.DragContent{Text: "drop me", Actions: fyne.DragMove}, true)

	runOnMain(func() {
		startDrag(w)
		w.moveMouse(200, 50)
		w.moveMouse(210, 60)
		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Release, 0)
	})

	if assert.Len(t, target.entered, 1) {
		assert.Equal(t, fyne.DragMove, target.entered[0].Action, "DragEntered receives the negotiated action")
		ev := target.entered[0]
		assert.Equal(t, fyne.NewPos(200, 50), ev.AbsolutePosition)
		origin := target.Position().AddXY(theme.Padding(), theme.Padding()) // in the padded content
		assert.Equal(t, ev.AbsolutePosition.Subtract(origin), ev.Position, "relative to the target")
	}
	assert.Len(t, target.moved, 1)
	if assert.Len(t, target.dropped, 1) {
		assert.Equal(t, "drop me", target.dropped[0].Data.Text())
		assert.Equal(t, []string{fyne.MimeTypeText}, target.dropped[0].Data.Types(), "no private types in-process")
	}
	assert.Zero(t, target.exited, "DragExited is not called after Dropped")
	assert.Equal(t, []fyne.DragAction{fyne.DragMove}, source.finished)
}

func TestWindow_DragSource_PointerStateRestored(t *testing.T) {
	w, source, _ := sourceAndTarget(t, &fyne.DragContent{Text: "x"}, true)

	runOnMain(func() {
		startDrag(w)
		w.moveMouse(200, 50)
		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Release, 0)

		assert.False(t, w.mouseDragStarted)
		assert.Zero(t, w.mouseButton)

		// MouseDown and MouseUp both went to the source
		assert.NotNil(t, source.popMouseEvent())
		up, _ := source.popMouseEvent().(*desktop.MouseEvent)
		if assert.NotNil(t, up, "the source received MouseUp") {
			assert.Equal(t, fyne.NewPos(200, 50), up.AbsolutePosition)
		}

		// a later click is a tap again, and a new drag can start
		w.moveMouse(20, 20)
		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Press, 0)
		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Release, 0)
		startDrag(w)
		assert.NotNil(t, d.drag, "a second drag started")
		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Release, 0)
	})

	assert.Len(t, source.tapEvents, 1, "the click after a drag is a tap")
	assert.Equal(t, 2, source.started)
	assert.Len(t, source.finished, 2)
}

func TestWindow_DragSource_RejectedTargetAskedOnce(t *testing.T) {
	w, source, target := sourceAndTarget(t, &fyne.DragContent{Text: "x"}, false)

	runOnMain(func() {
		startDrag(w)
		w.moveMouse(200, 50)
		w.moveMouse(210, 50)
		w.moveMouse(220, 50)
		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Release, 0)
	})

	assert.Len(t, target.entered, 1)
	assert.Empty(t, target.moved)
	assert.Empty(t, target.dropped)
	assert.Equal(t, []fyne.DragAction{fyne.DragNone}, source.finished)
}

func TestWindow_DragSource_EscapeCancels(t *testing.T) {
	w, source, target := sourceAndTarget(t, &fyne.DragContent{Text: "x"}, true)
	var typed []*fyne.KeyEvent
	w.canvas.SetOnTypedKey(func(ev *fyne.KeyEvent) { typed = append(typed, ev) })

	runOnMain(func() {
		startDrag(w)
		w.moveMouse(200, 50)
		w.window.keyPressed(w.viewport, glfw.KeyEscape, 0, glfw.Press, 0)
		w.window.keyPressed(w.viewport, glfw.KeyEscape, 0, glfw.Release, 0)
		assert.Nil(t, d.drag)

		w.moveMouse(210, 50)
		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Release, 0)
	})

	assert.Equal(t, 1, target.exited)
	assert.Empty(t, target.dropped, "the release after cancelling does not drop")
	assert.Equal(t, []fyne.DragAction{fyne.DragNone}, source.finished)
	assert.Empty(t, typed, "Escape was consumed by the drag")
}

func TestWindow_DragSource_OtherButtonDoesNotDrop(t *testing.T) {
	w, source, target := sourceAndTarget(t, &fyne.DragContent{Text: "x"}, true)

	runOnMain(func() {
		startDrag(w)
		w.moveMouse(200, 50)
		w.mouseClicked(w.viewport, glfw.MouseButton2, glfw.Press, 0)
		w.mouseClicked(w.viewport, glfw.MouseButton2, glfw.Release, 0)
		assert.NotNil(t, d.drag, "still dragging")
		assert.Empty(t, target.dropped)

		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Release, 0)
	})

	assert.Len(t, target.dropped, 1)
	assert.Equal(t, []fyne.DragAction{fyne.DragCopy}, source.finished)
}

func TestWindow_DragSource_Preview(t *testing.T) {
	w, _, _ := sourceAndTarget(t, &fyne.DragContent{Text: "a long text that is shortened in the preview"}, true)

	runOnMain(func() {
		startDrag(w)
		assert.NotNil(t, w.canvas.dragPreview)
		w.canvas.CheckDirtyAndClear()
		w.moveMouse(100, 60)
		assert.True(t, w.canvas.CheckDirtyAndClear(), "moving the preview repaints")
		assert.Equal(t, fyne.NewPos(100, 60).Add(previewOffset), w.canvas.dragPreview.pos)

		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Release, 0)
		assert.Nil(t, w.canvas.dragPreview)
	})
}

func TestWindow_Drop_LegacyCallback(t *testing.T) {
	w := createWindow("Test")
	w.Resize(fyne.NewSize(200, 200))
	file := storage.NewFileURI("/tmp/file.txt")

	runOnMain(func() {
		var got []fyne.URI
		w.SetOnDropped(func(_ fyne.Position, uris []fyne.URI) { got = uris })

		data := (&fyne.DragContent{URIs: []fyne.URI{file}}).AsData()
		assert.Equal(t, fyne.DragCopy, w.dndEnter(fyne.NewPos(50, 50), data, fyne.DragCopy|fyne.DragMove, fyne.DragNone, 0),
			"a window with SetOnDropped accepts files, as a copy")
		action, handled := w.dndDrop(fyne.NewPos(50, 50), 0)
		assert.True(t, handled)
		assert.Equal(t, fyne.DragCopy, action)
		assert.Equal(t, []fyne.URI{file}, got)

		text := (&fyne.DragContent{Text: "x"}).AsData()
		assert.Equal(t, fyne.DragNone, w.dndEnter(fyne.NewPos(50, 50), text, fyne.DragCopy, fyne.DragNone, 0), "text is not for SetOnDropped")
		w.dndLeave()
	})
}

func TestWindow_Drop_TargetBeforeLegacyCallback(t *testing.T) {
	w := createWindow("Test")
	target := newDropTarget(true)
	w.SetContent(target)
	w.Resize(fyne.NewSize(200, 200))

	runOnMain(func() {
		called := false
		w.SetOnDropped(func(fyne.Position, []fyne.URI) { called = true })

		data := (&fyne.DragContent{URIs: []fyne.URI{storage.NewFileURI("/tmp/a")}}).AsData()
		w.dndEnter(fyne.NewPos(50, 50), data, fyne.DragCopy, fyne.DragNone, 0)
		w.dndDrop(fyne.NewPos(50, 50), 0)
		assert.False(t, called)
	})
	assert.Len(t, target.dropped, 1)
}

func TestWindow_Drop_GLFWFilesReachTargets(t *testing.T) {
	w := createWindow("Test")
	target := newDropTarget(true)
	w.SetContent(target)
	w.Resize(fyne.NewSize(200, 200))

	runOnMain(func() {
		w.moveMouse(40, 40)
		dropped := w.viewport.SetDropCallback(nil)
		dropped(w.viewport, []string{"/tmp/a.txt"})
	})

	if assert.Len(t, target.dropped, 1) {
		assert.Equal(t, []fyne.URI{storage.NewFileURI("/tmp/a.txt")}, target.dropped[0].Data.URIs())
	}
}

func TestWindow_Drop_OverlayBlocksTarget(t *testing.T) {
	w := createWindow("Test")
	target := newDropTarget(true)
	w.SetContent(target)
	w.Resize(fyne.NewSize(200, 200))
	cover := canvas.NewRectangle(color.Black)
	cover.SetMinSize(fyne.NewSize(200, 200))

	runOnMain(func() {
		w.canvas.Overlays().Add(cover)
		defer w.canvas.Overlays().Remove(cover)

		data := (&fyne.DragContent{Text: "x"}).AsData()
		assert.Equal(t, fyne.DragNone, w.dndEnter(fyne.NewPos(50, 50), data, fyne.DragCopy, fyne.DragNone, 0))
		w.dndLeave()
	})
	assert.Empty(t, target.entered)
}

// fakeBackend takes every drag to the "OS", which then reports a result.
type fakeBackend struct {
	started []*dragOut
}

func (*fakeBackend) supports() bool       { return true }
func (*fakeBackend) attach(*window) error { return nil }
func (*fakeBackend) detach(*window)       {}
func (*fakeBackend) shutdown()            {}
func (f *fakeBackend) startDrag(_ *window, drag *dragOut) bool {
	f.started = append(f.started, drag)
	return true
}
func (*fakeBackend) cancelDrag(*dragOut) bool { return false }

func withFakeBackend(w *safeWindow) *fakeBackend {
	f := &fakeBackend{}
	saved := dndBackends
	dndBackends = []dndBackend{f}
	w.dndAttached = true
	w.window.onClosed = func() { dndBackends = saved }
	return f
}

func TestWindow_DragSource_NativeDrag(t *testing.T) {
	w, source, _ := sourceAndTarget(t, &fyne.DragContent{Text: "x", Actions: fyne.DragCopy | fyne.DragMove}, true)
	backend := withFakeBackend(w)
	defer w.Close()

	runOnMain(func() {
		startDrag(w)
		if !assert.Len(t, backend.started, 1) {
			return
		}
		assert.Equal(t, dragNative, d.drag.mode)
		assert.Nil(t, w.canvas.dragPreview, "the OS draws the native preview")
		assert.Contains(t, nativeTypes(d.drag), dnd.SessionType())

		// a drop onto our own window is recognised from the offered types
		own, allowed := d.ownDragData(nativeTypes(d.drag))
		assert.Equal(t, "x", own.Text())
		assert.Equal(t, fyne.DragCopy|fyne.DragMove, allowed)
		other, _ := d.ownDragData([]string{fyne.MimeTypeText, "application/x-fyne-drag-session-other"})
		assert.Nil(t, other)

		// the OS swallowed the release and reports the result
		d.finishDrag(fyne.DragMove)
		assert.Zero(t, w.mouseButton)
		assert.False(t, w.mouseDragStarted)
		assert.NotNil(t, source.popMouseEvent(), "MouseDown")
		assert.NotNil(t, source.popMouseEvent(), "the synthesised MouseUp")
	})
	assert.Equal(t, []fyne.DragAction{fyne.DragMove}, source.finished)
}

func TestWindow_DragSource_WindowClosed(t *testing.T) {
	w, source, _ := sourceAndTarget(t, &fyne.DragContent{Text: "x"}, true)

	runOnMain(func() {
		startDrag(w)
		w.moveMouse(200, 50)
		w.detachDnd()
		assert.Nil(t, d.drag)
		assert.Nil(t, w.dndIn)
	})
	assert.Equal(t, []fyne.DragAction{fyne.DragNone}, source.finished)
}

// sourceWithDraggable is a DragSource widget containing a Draggable, like an
// Entry and its scroll bar.
type sourceWithDraggable struct {
	widget.BaseWidget
	content  fyne.CanvasObject
	started  int
	finished []fyne.DragAction
}

func (s *sourceWithDraggable) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(s.content)
}

func (s *sourceWithDraggable) DragStarted(*fyne.DragEvent) *fyne.DragContent {
	s.started++
	return &fyne.DragContent{Text: "x"}
}
func (s *sourceWithDraggable) DragFinished(a fyne.DragAction) { s.finished = append(s.finished, a) }

func TestWindow_DragSource_DraggableInsideWins(t *testing.T) {
	inner := &draggableObject{Rectangle: canvas.NewRectangle(color.Black)}
	inner.Resize(fyne.NewSize(20, 100))
	inner.Move(fyne.NewPos(80, 0))
	bg := canvas.NewRectangle(color.White)
	bg.SetMinSize(fyne.NewSize(100, 100))
	bg.Resize(fyne.NewSize(100, 100))
	src := &sourceWithDraggable{content: container.NewWithoutLayout(bg, inner)}
	src.ExtendBaseWidget(src)

	w := createWindow("Test")
	w.SetContent(src)
	w.Resize(fyne.NewSize(200, 150))

	runOnMain(func() {
		w.moveMouse(90, 50) // over the inner Draggable
		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Press, 0)
		w.moveMouse(90, 70)
		assert.Nil(t, d.drag, "the Draggable inside takes the gesture")
		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Release, 0)

		w.moveMouse(30, 50) // elsewhere in the source
		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Press, 0)
		w.moveMouse(30, 70)
		assert.NotNil(t, d.drag)
		w.mouseClicked(w.viewport, glfw.MouseButton1, glfw.Release, 0)
	})

	assert.NotNil(t, inner.popDragEvent())
	assert.Equal(t, 1, src.started)
}
