package test

import (
	"image/color"
	"runtime"
	"testing"

	"fyne.io/fyne/v2"
	fynecanvas "fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testDropTarget struct {
	*fynecanvas.Rectangle
	accept  bool
	events  []string
	dropped []*fyne.DropEvent
}

func (t *testDropTarget) DragEntered(ev *fyne.DropEvent) bool {
	t.events = append(t.events, "entered")
	return t.accept
}

func (t *testDropTarget) DragMoved(*fyne.DropEvent) {
	t.events = append(t.events, "moved")
}

func (t *testDropTarget) DragExited() {
	t.events = append(t.events, "exited")
}

func (t *testDropTarget) Dropped(ev *fyne.DropEvent) {
	t.events = append(t.events, "dropped")
	t.dropped = append(t.dropped, ev)
}

type testDragSource struct {
	*fynecanvas.Rectangle
	content  *fyne.DragContent
	started  int
	finished []fyne.DragAction
}

func (s *testDragSource) DragStarted(*fyne.DragEvent) *fyne.DragContent {
	s.started++
	return s.content
}

func (s *testDragSource) DragFinished(a fyne.DragAction) {
	s.finished = append(s.finished, a)
}

func sized(o fyne.CanvasObject, w, h float32) fyne.CanvasObject {
	o.Resize(fyne.NewSize(w, h))
	return o
}

func TestDragAndDrop(t *testing.T) {
	source := &testDragSource{Rectangle: fynecanvas.NewRectangle(color.White), content: &fyne.DragContent{Text: "hello"}}
	target := &testDropTarget{Rectangle: fynecanvas.NewRectangle(color.White), accept: true}

	c := NewCanvas()
	c.SetContent(container.NewGridWithColumns(2,
		sized(source, 100, 100), sized(target, 100, 100)))
	c.Resize(fyne.NewSize(200, 100))

	DragAndDrop(c, fyne.NewPos(50, 50), fyne.NewPos(150, 50))

	assert.Equal(t, 1, source.started)
	assert.Equal(t, []fyne.DragAction{fyne.DragCopy}, source.finished)
	require.Len(t, target.dropped, 1)
	assert.Equal(t, "hello", target.dropped[0].Data.Text())
	assert.Equal(t, []string{"entered", "dropped"}, target.events)
}

func TestDragAndDropDeclined(t *testing.T) {
	source := &testDragSource{Rectangle: fynecanvas.NewRectangle(color.White), content: nil}
	target := &testDropTarget{Rectangle: fynecanvas.NewRectangle(color.White), accept: true}

	c := NewCanvas()
	c.SetContent(container.NewGridWithColumns(2,
		sized(source, 100, 100), sized(target, 100, 100)))
	c.Resize(fyne.NewSize(200, 100))

	DragAndDrop(c, fyne.NewPos(50, 50), fyne.NewPos(150, 50))

	assert.Equal(t, 1, source.started)
	assert.Empty(t, source.finished)
	assert.Empty(t, target.events)
}

func TestDropExternal(t *testing.T) {
	target := &testDropTarget{Rectangle: fynecanvas.NewRectangle(color.White), accept: true}
	c := NewCanvas()
	c.SetContent(sized(target, 100, 100))
	c.Resize(fyne.NewSize(100, 100))

	data := (&fyne.DragContent{Text: "from outside"}).AsData()
	action := Drop(c, fyne.NewPos(50, 50), data)

	assert.Equal(t, fyne.DragCopy, action)
	require.Len(t, target.dropped, 1)
	assert.Equal(t, "from outside", target.dropped[0].Data.Text())
}

func TestDropRejected(t *testing.T) {
	target := &testDropTarget{Rectangle: fynecanvas.NewRectangle(color.White), accept: false}
	c := NewCanvas()
	c.SetContent(sized(target, 100, 100))
	c.Resize(fyne.NewSize(100, 100))

	action := Drop(c, fyne.NewPos(50, 50), (&fyne.DragContent{Text: "x"}).AsData())
	assert.Equal(t, fyne.DragNone, action)
	assert.Empty(t, target.dropped)
}

func TestDragOver(t *testing.T) {
	target := &testDropTarget{Rectangle: fynecanvas.NewRectangle(color.White), accept: true}
	c := NewCanvas()
	c.SetContent(sized(target, 100, 100))
	c.Resize(fyne.NewSize(100, 100))

	accepted := DragOver(c, fyne.NewPos(50, 50), (&fyne.DragContent{Text: "x"}).AsData())
	assert.True(t, accepted)
	assert.Equal(t, []string{"entered", "exited"}, target.events, "the drag moves away again")

	empty := NewCanvas()
	empty.SetContent(sized(fynecanvas.NewRectangle(color.White), 100, 100))
	empty.Resize(fyne.NewSize(100, 100))
	accepted = DragOver(empty, fyne.NewPos(50, 50), (&fyne.DragContent{Text: "x"}).AsData())
	assert.False(t, accepted)
}

type mouseDragSource struct {
	fynecanvas.Rectangle
	events []string
	action fyne.DragAction
}

func (m *mouseDragSource) MouseDown(*desktop.MouseEvent) { m.events = append(m.events, "down") }
func (m *mouseDragSource) MouseUp(*desktop.MouseEvent)   { m.events = append(m.events, "up") }
func (m *mouseDragSource) DragStarted(*fyne.DragEvent) *fyne.DragContent {
	m.events = append(m.events, "started")
	return &fyne.DragContent{Text: "x", Actions: fyne.DragCopy | fyne.DragMove}
}
func (m *mouseDragSource) DragFinished(a fyne.DragAction) {
	m.events = append(m.events, "finished")
	m.action = a
}

func TestDragAndDrop_PointerEvents(t *testing.T) {
	src := &mouseDragSource{}
	src.Resize(fyne.NewSize(100, 100))
	target := &testDropTarget{Rectangle: fynecanvas.NewRectangle(color.White), accept: true}
	target.Resize(fyne.NewSize(100, 100))
	target.Move(fyne.NewPos(100, 0))
	c := NewCanvas()
	c.SetContent(container.NewWithoutLayout(src, target))
	c.Resize(fyne.NewSize(200, 100))

	DragAndDrop(c, fyne.NewPos(50, 50), fyne.NewPos(150, 50))
	assert.Equal(t, []string{"down", "started", "up", "finished"}, src.events)
	assert.Equal(t, fyne.DragCopy, src.action)

	src.events = nil
	DragAndDropWithModifier(c, fyne.NewPos(50, 50), fyne.NewPos(150, 50), moveModifier())
	assert.Equal(t, fyne.DragMove, src.action)
}

func moveModifier() fyne.KeyModifier {
	if runtime.GOOS == "darwin" {
		return fyne.KeyModifierSuper
	}
	return fyne.KeyModifierShift
}
