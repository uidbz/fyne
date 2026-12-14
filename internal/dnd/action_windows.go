//go:build windows

package dnd

import "fyne.io/fyne/v2"

// requestedAction maps modifier keys to an action using Windows style:
// Shift means move, Ctrl means copy and Ctrl+Shift means link.
func requestedAction(mods fyne.KeyModifier) fyne.DragAction {
	shift := mods&fyne.KeyModifierShift != 0
	ctrl := mods&fyne.KeyModifierControl != 0
	switch {
	case ctrl && shift:
		return fyne.DragLink
	case ctrl:
		return fyne.DragCopy
	case shift:
		return fyne.DragMove
	}
	return fyne.DragNone
}
