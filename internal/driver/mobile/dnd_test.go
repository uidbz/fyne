package mobile

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	fynecanvas "fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/mobile"
	"github.com/stretchr/testify/assert"
)

type touchDragSource struct {
	*fynecanvas.Rectangle
	started, cancelled int
	finished           []fyne.DragAction
}

func (s *touchDragSource) DragStarted(*fyne.DragEvent) *fyne.DragContent {
	s.started++
	return &fyne.DragContent{Text: "x"}
}
func (s *touchDragSource) DragFinished(a fyne.DragAction) { s.finished = append(s.finished, a) }
func (s *touchDragSource) TouchDown(*mobile.TouchEvent)   {}
func (s *touchDragSource) TouchUp(*mobile.TouchEvent)     {}
func (s *touchDragSource) TouchCancel(*mobile.TouchEvent) { s.cancelled++ }

type touchDropTarget struct {
	*fynecanvas.Rectangle
	dropped []string
}

func (t *touchDropTarget) DragEntered(*fyne.DropEvent) bool { return true }
func (t *touchDropTarget) Dropped(ev *fyne.DropEvent)       { t.dropped = append(t.dropped, ev.Data.Text()) }

func newTouchDnD() (*canvas, *touchDragSource, *touchDropTarget) {
	c := newCanvas(fyne.CurrentDevice()).(*canvas)
	src := &touchDragSource{Rectangle: fynecanvas.NewRectangle(color.White)}
	dst := &touchDropTarget{Rectangle: fynecanvas.NewRectangle(color.Black)}
	c.SetContent(container.NewGridWithColumns(2, src, dst))
	c.Resize(fyne.NewSize(200, 100))
	return c, src, dst
}

func noDrag(fyne.Draggable, *fyne.DragEvent) {}

func Test_canvas_DragAndDrop(t *testing.T) {
	c, src, dst := newTouchDnD()

	c.tapDown(fyne.NewPos(20, 50), 0)
	c.tapMove(fyne.NewPos(40, 50), 0, noDrag)
	c.tapMove(fyne.NewPos(150, 50), 0, noDrag)
	c.tapMove(fyne.NewPos(160, 50), 0, noDrag)
	c.tapUp(fyne.NewPos(160, 50), 0, nil, nil, nil, noDrag)

	assert.Equal(t, 1, src.started, "asked once per touch")
	assert.Equal(t, 1, src.cancelled, "the touch moved to the drag and drop")
	assert.Equal(t, []fyne.DragAction{fyne.DragCopy}, src.finished)
	assert.Equal(t, []string{"x"}, dst.dropped)
	assert.Nil(t, c.dndSession)
}

func Test_canvas_DragAndDropCancelledBySecondTouch(t *testing.T) {
	c, src, dst := newTouchDnD()

	c.tapDown(fyne.NewPos(20, 50), 0)
	c.tapMove(fyne.NewPos(40, 50), 0, noDrag)
	c.tapDown(fyne.NewPos(150, 50), 1) // another finger
	c.tapMove(fyne.NewPos(150, 60), 0, noDrag)
	c.tapUp(fyne.NewPos(150, 60), 0, nil, nil, nil, noDrag)

	assert.Equal(t, []fyne.DragAction{fyne.DragNone}, src.finished)
	assert.Empty(t, dst.dropped)
}
