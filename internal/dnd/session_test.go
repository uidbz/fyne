package dnd

import (
	"image"
	"image/color"
	"runtime"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
)

// simpleCanvas hit-tests against a fixed list of objects with known geometry.
type simpleCanvas struct {
	objects []fyne.CanvasObject
	sizes   map[fyne.CanvasObject]fyne.Position // top-left
}

func (c *simpleCanvas) FindObject(pos fyne.Position, match func(fyne.CanvasObject) bool) (fyne.CanvasObject, fyne.Position) {
	for i := len(c.objects) - 1; i >= 0; i-- {
		o := c.objects[i]
		topLeft := c.sizes[o]
		w, h := o.Size().Width, o.Size().Height
		if pos.X >= topLeft.X && pos.X < topLeft.X+w && pos.Y >= topLeft.Y && pos.Y < topLeft.Y+h {
			if match(o) {
				return o, pos.Subtract(topLeft)
			}
		}
	}
	return nil, fyne.Position{}
}

type eventLog struct {
	events []string
}

type target struct {
	canvas.Rectangle
	log        *eventLog
	accept     bool
	dropAction fyne.DragAction
}

func newTarget(log *eventLog, accept bool) *target {
	return &target{Rectangle: *canvas.NewRectangle(color.White), log: log, accept: accept}
}

func (t *target) DragEntered(ev *fyne.DropEvent) bool {
	t.log.events = append(t.log.events, "entered")
	return t.accept
}

func (t *target) Dropped(ev *fyne.DropEvent) {
	t.log.events = append(t.log.events, "dropped")
	t.dropAction = ev.Action
}

type hoverTarget struct {
	target
}

func newHoverTarget(log *eventLog, accept bool) *hoverTarget {
	h := &hoverTarget{target: *newTarget(log, accept)}
	return h
}

func (t *hoverTarget) DragMoved(ev *fyne.DropEvent) {
	t.log.events = append(t.log.events, "moved")
}

func (t *hoverTarget) DragExited() {
	t.log.events = append(t.log.events, "exited")
}

func testCanvas(objs ...fyne.CanvasObject) *simpleCanvas {
	c := &simpleCanvas{sizes: make(map[fyne.CanvasObject]fyne.Position)}
	for i, o := range objs {
		o.Resize(fyne.NewSize(100, 100))
		o.Move(fyne.NewPos(float32(i)*100, 0))
		c.objects = append(c.objects, o)
		c.sizes[o] = o.Position()
	}
	return c
}

func textData() fyne.DragData {
	return (&fyne.DragContent{Text: "hello", Preview: image.NewRGBA(image.Rect(0, 0, 1, 1))}).AsData()
}

func TestSession_Lifecycle(t *testing.T) {
	log := &eventLog{}
	c := testCanvas(newHoverTarget(log, true))
	s := NewSession(textData(), fyne.DragCopy)

	if a := s.Move(c, fyne.NewPos(10, 10), 0); a != fyne.DragCopy {
		t.Fatalf("move onto target: got %v", a)
	}
	s.Move(c, fyne.NewPos(50, 50), 0)
	s.Leave()

	want := []string{"entered", "moved", "exited"}
	assertEvents(t, log.events, want)
}

func TestSession_RejectedTargetNotAskedAgain(t *testing.T) {
	log := &eventLog{}
	c := testCanvas(newTarget(log, false))
	s := NewSession(textData(), fyne.DragCopy)

	if a := s.Move(c, fyne.NewPos(10, 10), 0); a != fyne.DragNone {
		t.Fatalf("rejected target: got %v", a)
	}
	s.Move(c, fyne.NewPos(20, 10), 0)
	s.Move(c, fyne.NewPos(30, 10), 0)

	assertEvents(t, log.events, []string{"entered"})
}

func TestSession_TargetSwitchExitsOldFirst(t *testing.T) {
	log := &eventLog{}
	old := newHoverTarget(log, true)
	c := testCanvas(old, newHoverTarget(log, true))
	s := NewSession(textData(), fyne.DragCopy)

	s.Move(c, fyne.NewPos(10, 10), 0)
	s.Move(c, fyne.NewPos(110, 10), 0)

	assertEvents(t, log.events, []string{"entered", "exited", "entered"})
}

func TestSession_DropSkipsExited(t *testing.T) {
	log := &eventLog{}
	tgt := newHoverTarget(log, true)
	c := testCanvas(tgt)
	s := NewSession(textData(), fyne.DragCopy)

	s.Move(c, fyne.NewPos(10, 10), 0)
	action, handled := s.Drop(c, fyne.NewPos(20, 10), 0)
	if !handled || action != fyne.DragCopy {
		t.Fatalf("drop: action=%v handled=%v", action, handled)
	}
	if tgt.dropAction != fyne.DragCopy {
		t.Fatalf("dropped action: got %v", tgt.dropAction)
	}

	assertEvents(t, log.events, []string{"entered", "dropped"})
}

func TestSession_DropOnEmpty(t *testing.T) {
	log := &eventLog{}
	c := testCanvas(newTarget(log, true))
	s := NewSession(textData(), fyne.DragCopy)

	action, handled := s.Drop(c, fyne.NewPos(900, 900), 0)
	if handled || action != fyne.DragNone {
		t.Fatalf("drop on empty: action=%v handled=%v", action, handled)
	}
	assertEvents(t, log.events, nil)
}

func TestSession_DropAfterMoveOntoNewTarget(t *testing.T) {
	log := &eventLog{}
	c := testCanvas(newHoverTarget(log, true))
	s := NewSession(textData(), fyne.DragCopy)

	s.Move(c, fyne.NewPos(900, 900), 0) // not over anything
	// a native backend can drop right after a position update on the new spot
	action, handled := s.Drop(c, fyne.NewPos(10, 10), 0)
	if !handled || action != fyne.DragCopy {
		t.Fatalf("drop: action=%v handled=%v", action, handled)
	}
	assertEvents(t, log.events, []string{"entered", "dropped"})
}

// moveModifier returns the modifier that requests a move on this platform.
func moveModifier() fyne.KeyModifier {
	if runtime.GOOS == "darwin" {
		return fyne.KeyModifierSuper
	}
	return fyne.KeyModifierShift
}

func TestSession_Negotiation(t *testing.T) {
	log := &eventLog{}
	c := testCanvas(newTarget(log, true))
	s := NewSession(textData(), fyne.DragCopy|fyne.DragMove)

	if a := s.Move(c, fyne.NewPos(10, 10), moveModifier()); a != fyne.DragMove {
		t.Fatalf("move modifier with copy|move allowed: got %v", a)
	}
	if a := s.Move(c, fyne.NewPos(11, 10), 0); a != fyne.DragCopy {
		t.Fatalf("no modifier with copy|move allowed: got %v", a)
	}

	s2 := NewSession(textData(), fyne.DragCopy)
	if a := s2.Move(c, fyne.NewPos(10, 10), moveModifier()); a != fyne.DragCopy {
		t.Fatalf("move modifier with only copy allowed: got %v", a)
	}

	s3 := NewSession(textData(), fyne.DragMove)
	if a := s3.Move(c, fyne.NewPos(10, 10), 0); a != fyne.DragMove {
		t.Fatalf("only move allowed: got %v", a)
	}
}

func TestSession_EnteredGetsNegotiatedAction(t *testing.T) {
	var got fyne.DragAction
	tgt := &actionTarget{seen: &got}
	tgt.Resize(fyne.NewSize(100, 100))
	c := &simpleCanvas{objects: []fyne.CanvasObject{tgt}, sizes: map[fyne.CanvasObject]fyne.Position{tgt: {}}}

	s := NewSession(textData(), fyne.DragMove|fyne.DragLink)
	s.Move(c, fyne.NewPos(10, 10), 0)
	if got != fyne.DragMove {
		t.Fatalf("DragEntered action = %v, want move", got)
	}
}

func TestSession_SetAllowed(t *testing.T) {
	log := &eventLog{}
	tgt := newTarget(log, true)
	c := testCanvas(tgt)
	s := NewSession(textData(), fyne.DragCopy|fyne.DragMove)
	s.Move(c, fyne.NewPos(10, 10), 0)

	s.SetAllowed(fyne.DragMove) // the OS chose move
	action, handled := s.Drop(c, fyne.NewPos(10, 10), 0)
	if !handled || action != fyne.DragMove || tgt.dropAction != fyne.DragMove {
		t.Fatalf("drop after SetAllowed: %v %v %v", action, handled, tgt.dropAction)
	}
}

func TestSession_RejectedAskedAgainAfterLeaving(t *testing.T) {
	log := &eventLog{}
	c := testCanvas(newTarget(log, false))
	s := NewSession(textData(), fyne.DragCopy)

	s.Move(c, fyne.NewPos(10, 10), 0)
	s.Move(c, fyne.NewPos(20, 20), 0)
	s.Move(c, fyne.NewPos(500, 500), 0) // outside the target
	s.Move(c, fyne.NewPos(10, 10), 0)
	assertEvents(t, log.events, []string{"entered", "entered"})
	if s.Accepted() {
		t.Fatal("a rejecting target must not be accepted")
	}
}

type actionTarget struct {
	canvas.Rectangle
	seen *fyne.DragAction
}

func (a *actionTarget) DragEntered(ev *fyne.DropEvent) bool {
	*a.seen = ev.Action
	return true
}

func (a *actionTarget) Dropped(*fyne.DropEvent) {}

func TestFirstAllowed(t *testing.T) {
	cases := []struct {
		in   fyne.DragAction
		want fyne.DragAction
	}{
		{fyne.DragCopy, fyne.DragCopy},
		{fyne.DragMove, fyne.DragMove},
		{fyne.DragLink, fyne.DragLink},
		{fyne.DragMove | fyne.DragLink, fyne.DragMove},
		{fyne.DragCopy | fyne.DragMove | fyne.DragLink, fyne.DragCopy},
		{fyne.DragNone, fyne.DragNone},
	}
	for _, tc := range cases {
		if got := firstAllowed(tc.in); got != tc.want {
			t.Errorf("firstAllowed(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestNegotiate(t *testing.T) {
	if got := negotiate(fyne.DragCopy, fyne.DragMove); got != fyne.DragCopy {
		t.Errorf("disallowed request: got %v", got)
	}
	if got := negotiate(fyne.DragCopy|fyne.DragMove, fyne.DragMove); got != fyne.DragMove {
		t.Errorf("allowed request: got %v", got)
	}
	if got := negotiate(fyne.DragNone, fyne.DragCopy); got != fyne.DragNone {
		t.Errorf("nothing allowed: got %v", got)
	}
}

func assertEvents(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("events %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events %v, want %v", got, want)
		}
	}
}

func TestSession_Requested(t *testing.T) {
	log := &eventLog{}
	tgt := newTarget(log, true)
	c := testCanvas(tgt)
	s := NewSession(textData(), fyne.DragCopy|fyne.DragMove)
	s.SetRequested(fyne.DragMove)

	if a := s.Move(c, fyne.NewPos(10, 10), 0); a != fyne.DragMove {
		t.Fatalf("requested move: got %v", a)
	}
	s.SetRequested(fyne.DragLink) // not allowed
	if a := s.Move(c, fyne.NewPos(11, 10), 0); a != fyne.DragCopy {
		t.Fatalf("requested action not allowed: got %v", a)
	}
}
