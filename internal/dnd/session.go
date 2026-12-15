// Package dnd implements the shared drag and drop session logic used by the
// GLFW, mobile and test drivers. It implements the semantics documented on the
// fyne.DragSource, fyne.DropTarget and fyne.DropHoverable interfaces, so that
// every driver behaves identically.
package dnd

import (
	"fyne.io/fyne/v2"
)

// Canvas is the minimal canvas access needed by a Session: hit testing, where
// the returned position is relative to the found object.
type Canvas interface {
	FindObject(pos fyne.Position, match func(fyne.CanvasObject) bool) (fyne.CanvasObject, fyne.Position)
}

// Session tracks one drag over one canvas (window). It drives the
// DragEntered / DragMoved / DragExited / Dropped lifecycle described by
// fyne.DropTarget and reports the negotiated action for each update.
//
// All methods must be called on the Fyne main goroutine.
type Session struct {
	data     fyne.DragData
	allowed  fyne.DragAction
	target   fyne.DropTarget    // current accepted target, nil if none
	targetOb fyne.CanvasObject  // the object the target belongs to
	hover    fyne.DropHoverable // target when it also implements DropHoverable
	rejected fyne.CanvasObject  // target that returned false, it is not asked again until the pointer leaves it
	action   fyne.DragAction    // last negotiated action for the current target

	requested fyne.DragAction // the action the source asked for, if it says
}

// NewSession begins tracking a drag that offers the given content, with the
// mask of actions the source allows. A zero mask means fyne.DragCopy.
func NewSession(data fyne.DragData, allowed fyne.DragAction) *Session {
	if allowed == fyne.DragNone {
		allowed = fyne.DragCopy
	}
	return &Session{data: data, allowed: allowed}
}

// Data returns the content offered by this drag.
func (s *Session) Data() fyne.DragData {
	return s.data
}

// Allowed returns the action mask offered by the source.
func (s *Session) Allowed() fyne.DragAction {
	return s.allowed
}

// SetAllowed updates the action mask, for example when the operating system
// reports a change in the actions the source offers, or the final action it
// chose before a drop. A zero mask means fyne.DragCopy.
func (s *Session) SetAllowed(allowed fyne.DragAction) {
	if allowed == fyne.DragNone {
		allowed = fyne.DragCopy
	}
	s.allowed = allowed
}

// SetRequested records the action the source asks for, as some platforms
// let the source apply the modifier keys. It is used when it is allowed and
// the modifier keys do not ask for another.
func (s *Session) SetRequested(action fyne.DragAction) {
	s.requested = action
}

// Action returns the last negotiated action, fyne.DragNone when nothing accepts.
func (s *Session) Action() fyne.DragAction {
	return s.action
}

// Accepted reports whether a DropTarget currently accepts the drag.
func (s *Session) Accepted() bool {
	return s.target != nil
}

// Move updates the pointer position for this drag. It hit-tests for a
// fyne.DropTarget, running the enter/exit lifecycle as required, and returns
// the negotiated action (fyne.DragNone when no target accepts the drag).
func (s *Session) Move(c Canvas, abs fyne.Position, mods fyne.KeyModifier) fyne.DragAction {
	obj, pos := findTarget(c, abs)
	action := s.negotiate(mods)

	switch {
	case obj == nil:
		s.exitTarget()
		s.rejected = nil
		s.action = fyne.DragNone
		return s.action
	case obj == s.targetOb:
		s.action = action
		if s.hover != nil {
			s.hover.DragMoved(s.event(abs, pos, action))
		}
		return s.action
	case obj == s.rejected:
		s.action = fyne.DragNone
		return s.action
	}

	s.exitTarget()
	s.rejected = nil
	candidate := obj.(fyne.DropTarget)
	if !candidate.DragEntered(s.event(abs, pos, action)) {
		s.rejected = obj
		s.action = fyne.DragNone
		return s.action
	}

	s.target = candidate
	s.targetOb = obj
	if h, ok := obj.(fyne.DropHoverable); ok {
		s.hover = h
	}
	s.action = action
	return s.action
}

// Leave ends the drag without a drop, running DragExited on any accepted target.
func (s *Session) Leave() {
	s.exitTarget()
	s.rejected = nil
	s.action = fyne.DragNone
}

// Drop completes the drag at the given position. It returns the performed
// action and whether a target handled the drop. When no target accepted the
// content (fyne.DragNone, false) the caller may run its fallback behaviour.
func (s *Session) Drop(c Canvas, abs fyne.Position, mods fyne.KeyModifier) (fyne.DragAction, bool) {
	obj, pos := findTarget(c, abs)

	// if the drop landed on a different object than our last move saw, follow
	// the lifecycle properly before delivering the content
	if obj == nil || obj != s.targetOb {
		s.Move(c, abs, mods)
	}

	target := s.target
	s.target, s.targetOb, s.hover, s.rejected = nil, nil, nil, nil // DragExited is not called after Dropped
	if target == nil {
		s.action = fyne.DragNone
		return fyne.DragNone, false
	}

	s.action = s.negotiate(mods)
	target.Dropped(s.event(abs, pos, s.action))
	return s.action, true
}

func (s *Session) negotiate(mods fyne.KeyModifier) fyne.DragAction {
	if requested := requestedAction(mods); requested != fyne.DragNone && s.allowed&requested != 0 {
		return requested
	}
	if s.requested != fyne.DragNone && s.allowed&s.requested != 0 {
		return s.requested
	}
	return firstAllowed(s.allowed)
}

func (s *Session) exitTarget() {
	hover := s.hover
	s.target, s.targetOb, s.hover = nil, nil, nil
	if hover != nil {
		hover.DragExited()
	}
}

func (s *Session) event(abs, pos fyne.Position, action fyne.DragAction) *fyne.DropEvent {
	return &fyne.DropEvent{
		PointEvent: fyne.PointEvent{Position: pos, AbsolutePosition: abs},
		Data:       s.data,
		Action:     action,
	}
}

func findTarget(c Canvas, abs fyne.Position) (fyne.CanvasObject, fyne.Position) {
	return c.FindObject(abs, func(o fyne.CanvasObject) bool {
		_, ok := o.(fyne.DropTarget)
		return ok
	})
}
