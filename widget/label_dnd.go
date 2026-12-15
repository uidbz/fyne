package widget

import (
	"fyne.io/fyne/v2"
)

// DragStarted implements fyne.DragSource: dragging out of the selection of a
// selectable label offers that text to other widgets, windows or applications.
// Labels are never moved, so only a copy is offered.
//
// Since: 2.9
func (l *Label) DragStarted(d *fyne.DragEvent) *fyne.DragContent {
	if !l.Selectable || l.selection == nil || fyne.CurrentDevice().IsMobile() {
		return nil // on mobile a drag scrolls
	}

	text := l.selection.SelectedText()
	if text == "" {
		return nil
	}
	if !l.selection.covers(d.Position) {
		return nil // the drag did not start in the selection
	}

	l.selection.pressInSelection = false // keep the selection when the button is released
	return &fyne.DragContent{Text: text, Actions: fyne.DragCopy}
}

// DragFinished implements fyne.DragSource. The text of a label is not taken
// away by a move, so there is nothing to do.
//
// Since: 2.9
func (*Label) DragFinished(fyne.DragAction) {
}
