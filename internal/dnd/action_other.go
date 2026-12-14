//go:build !windows && !darwin

package dnd

import "fyne.io/fyne/v2"

// requestedAction maps modifier keys to an action using X11/Wayland style:
// Shift means move, Ctrl means copy.
func requestedAction(mods fyne.KeyModifier) fyne.DragAction {
	switch {
	case mods&fyne.KeyModifierShift != 0:
		return fyne.DragMove
	case mods&fyne.KeyModifierControl != 0:
		return fyne.DragCopy
	}
	return fyne.DragNone
}
