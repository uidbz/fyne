//go:build darwin

package dnd

import "fyne.io/fyne/v2"

// requestedAction maps modifier keys to an action using macOS style:
// Option means copy and Cmd means move.
func requestedAction(mods fyne.KeyModifier) fyne.DragAction {
	switch {
	case mods&fyne.KeyModifierAlt != 0:
		return fyne.DragCopy
	case mods&fyne.KeyModifierSuper != 0:
		return fyne.DragMove
	}
	return fyne.DragNone
}
