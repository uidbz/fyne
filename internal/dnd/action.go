package dnd

import "fyne.io/fyne/v2"

// NegotiateAction determines the action for a drag, given the mask of actions
// allowed by the source and the modifier keys held by the user. The rules
// follow platform conventions and are implemented in the build-tagged files
// action_windows.go, action_darwin.go and action_other.go.
func NegotiateAction(allowed fyne.DragAction, mods fyne.KeyModifier) fyne.DragAction {
	return negotiate(allowed, requestedAction(mods))
}

// negotiate uses the requested action when the source allows it, otherwise it
// falls back to the first allowed action.
func negotiate(allowed, requested fyne.DragAction) fyne.DragAction {
	if requested != fyne.DragNone && allowed&requested != 0 {
		return requested
	}
	return firstAllowed(allowed)
}

// firstAllowed returns the first action in the order Copy, Move, Link.
func firstAllowed(allowed fyne.DragAction) fyne.DragAction {
	for _, action := range []fyne.DragAction{fyne.DragCopy, fyne.DragMove, fyne.DragLink} {
		if allowed&action != 0 {
			return action
		}
	}
	return fyne.DragNone
}
