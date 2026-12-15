package widget

import (
	"slices"

	"fyne.io/fyne/v2"
)

// entryDrag tracks a drag of selected text that started in an Entry.
type entryDrag struct {
	start, end int  // the dragged text range
	handled    bool // the drop was handled by this entry itself
}

// DragStarted implements fyne.DragSource: dragging a selected part of the text
// offers it to other widgets, windows or applications. A press that is not
// inside the selection returns nil, so dragging to select text keeps working.
//
// Since: 2.9
func (e *Entry) DragStarted(d *fyne.DragEvent) *fyne.DragContent {
	if !e.canDragSelection() || e.sel == nil {
		return nil
	}
	e.syncSelectable()
	if !e.sel.covers(e.textPosition(d.Position)) {
		return nil // not a selection drag: let the selection follow the pointer
	}

	text := e.sel.SelectedText()
	if text == "" {
		return nil
	}

	e.sel.pressInSelection = false // keep the selection when the button is released
	start, end := e.sel.selection()
	e.dragOut = &entryDrag{start: start, end: end}
	return &fyne.DragContent{Text: text, Actions: fyne.DragCopy | fyne.DragMove}
}

// DragFinished implements fyne.DragSource: when the text was moved the dragged
// selection is removed from this entry.
//
// Since: 2.9
func (e *Entry) DragFinished(action fyne.DragAction) {
	drag := e.dragOut
	e.dragOut = nil
	if drag == nil || drag.handled || action != fyne.DragMove || e.Disabled() {
		return
	}

	e.syncSelectable()
	start, end := e.sel.selection()
	if start != drag.start || end != drag.end {
		return // the text changed while dragging, do not remove something else
	}
	e.eraseSelectionAndUpdate()
	e.Refresh()
}

// DragEntered implements fyne.DropTarget: plain text is accepted by an enabled
// entry. Drags that offer files are left to Window.SetOnDropped.
//
// Since: 2.9
func (e *Entry) DragEntered(ev *fyne.DropEvent) bool {
	if e.Disabled() || ev.Data == nil {
		return false
	}

	types := ev.Data.Types()
	return slices.Contains(types, fyne.MimeTypeText) && !slices.Contains(types, fyne.MimeTypeURIList)
}

// DragMoved implements fyne.DropHoverable: without a selection the caret
// follows the pointer to show where the text will be inserted.
//
// Since: 2.9
func (e *Entry) DragMoved(ev *fyne.DropEvent) {
	e.syncSelectable()
	if e.sel.selecting {
		return // moving the caret would change the selection shown
	}
	if e.dropCaret == nil {
		e.dropCaret = &[2]int{e.CursorRow, e.CursorColumn}
	}
	e.updateMousePointer(e.textPosition(ev.Position), false)
	e.Refresh()
}

// DragExited implements fyne.DropHoverable: the caret is restored.
//
// Since: 2.9
func (e *Entry) DragExited() {
	if e.dropCaret == nil {
		return
	}
	e.CursorRow, e.CursorColumn = e.dropCaret[0], e.dropCaret[1]
	e.dropCaret = nil
	e.syncSelectable()
	e.Refresh()
}

// Dropped implements fyne.DropTarget: the text is inserted at the drop position.
//
// Since: 2.9
func (e *Entry) Dropped(ev *fyne.DropEvent) {
	e.dropCaret = nil
	if e.Disabled() || ev.Data == nil {
		return
	}
	text := ev.Data.Text()
	if text == "" {
		return
	}
	if !e.MultiLine {
		text = singleLine(text)
	}

	e.syncSelectable()
	row, col := e.sel.getRowCol(e.textPosition(ev.Position))
	offset := textPosFromRowCol(row, col, e.textProvider())

	if drag := e.dragOut; drag != nil {
		// dropped onto the entry it was dragged from
		drag.handled = true
		if offset >= drag.start && offset <= drag.end {
			return // dropped onto itself: nothing changes
		}
		if ev.Action == fyne.DragMove {
			e.eraseSelection()
			if offset > drag.end {
				offset -= drag.end - drag.start
			}
		}
	}

	e.sel.selecting = false
	e.CursorRow, e.CursorColumn = e.rowColFromTextPos(offset)
	e.syncSelectable()
	e.insertText(text)
	e.requestFocus()
}

// canDragSelection reports whether the selection can be dragged out. On
// mobile a drag scrolls the entry instead.
func (e *Entry) canDragSelection() bool {
	return !e.Disabled() && !e.Password && !fyne.CurrentDevice().IsMobile()
}

// textPosition converts a position relative to this entry into the coordinate
// space of its text, accounting for any scrolling.
func (e *Entry) textPosition(p fyne.Position) fyne.Position {
	if e.scroller != nil {
		p = p.Add(e.scroller.Offset)
	}
	return p
}

// singleLine joins the lines of dropped text for a single line entry.
func singleLine(text string) string {
	out := make([]rune, 0, len(text))
	for _, r := range text {
		switch r {
		case '\r':
			continue
		case '\n':
			r = ' '
		}
		out = append(out, r)
	}
	return string(out)
}
