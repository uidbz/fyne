package widget

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/test"
)

// textPosFor finds a position inside the entry that its own hit test maps to
// the given row and column, so tests do not depend on font metrics. The
// position is in the middle of the character before the column boundary, so
// it is covered by a selection that ends at that column.
func textPosFor(e *Entry, row, col int) fyne.Position {
	e.syncSelectable()
	return textPosForSel(e.sel, row, col)
}

func textPosForSel(s *selectable, row, col int) fyne.Position {
	first, last := fyne.Position{}, fyne.Position{}
	found := false
	for y := 0; y < 40; y++ {
		for x := 0; x < 400; x++ {
			p := fyne.NewPos(float32(x), float32(y))
			if r, c := s.getRowCol(p); r == row && c == col {
				if !found {
					first, found = p, true
				}
				last = p
			}
		}
		if found {
			break
		}
	}
	return fyne.NewPos((first.X+last.X)/2, first.Y)
}

// insideChar returns a position over the character starting at col.
func insideChar(e *Entry, col int) fyne.Position {
	a, b := textPosFor(e, 0, col), textPosFor(e, 0, col+1)
	return fyne.NewPos((a.X+b.X)/2, a.Y)
}

func moveModifier() fyne.KeyModifier {
	if runtime.GOOS == "darwin" {
		return fyne.KeyModifierSuper
	}
	return fyne.KeyModifierShift
}

func showEntries(t *testing.T, texts ...string) ([]*Entry, fyne.Canvas) {
	t.Helper()

	entries := make([]*Entry, len(texts))
	objs := make([]fyne.CanvasObject, len(texts))
	for i, text := range texts {
		entries[i] = NewEntry()
		entries[i].SetText(text)
		entries[i].Move(fyne.NewPos(0, float32(i)*50))
		entries[i].Resize(fyne.NewSize(300, 40))
		objs[i] = entries[i]
	}

	w := test.NewWindow(&fyne.Container{Objects: objs})
	t.Cleanup(w.Close)
	w.SetPadded(false)
	w.Resize(fyne.NewSize(300, float32(len(objs))*50))
	return entries, w.Canvas()
}

// selectText selects from fromCol to toCol, as a drag selection would.
func selectText(e *Entry, fromCol, toCol int) {
	e.CursorRow, e.CursorColumn = 0, toCol
	e.syncSelectable()
	e.sel.selectRow, e.sel.selectColumn = 0, fromCol
	e.sel.selecting = true
}

func abs(_ fyne.Canvas, e *Entry, p fyne.Position) fyne.Position {
	return p.Add(e.Position())
}

func TestEntry_DragSelectionToAnotherEntry(t *testing.T) {
	entries, c := showEntries(t, "hello world", "into ")
	from, to := entries[0], entries[1]
	selectText(from, 6, 11)

	test.DragAndDrop(c, abs(c, from, insideChar(from, 7)), abs(c, to, textPosFor(to, 0, 5)))

	assert.Equal(t, "into world", to.Text)
	assert.Equal(t, "hello world", from.Text, "copied by default")
	assert.Equal(t, "world", from.SelectedText(), "the selection survives a copy")
}

func TestEntry_DragSelectionMoved(t *testing.T) {
	entries, c := showEntries(t, "hello world", "into ")
	from, to := entries[0], entries[1]
	selectText(from, 5, 11)

	test.DragAndDropWithModifier(c, abs(c, from, insideChar(from, 7)), abs(c, to, textPosFor(to, 0, 5)), moveModifier())

	assert.Equal(t, "into  world", to.Text)
	assert.Equal(t, "hello", from.Text)
}

func TestEntry_ClickInSelectionClears(t *testing.T) {
	entries, _ := showEntries(t, "hello world")
	e := entries[0]
	selectText(e, 6, 11)

	ev := &desktop.MouseEvent{Button: desktop.MouseButtonPrimary}
	ev.Position = insideChar(e, 7)
	e.MouseDown(ev)
	assert.Equal(t, "world", e.SelectedText(), "a press keeps the selection, it may be dragged")
	e.MouseUp(ev)
	assert.Equal(t, "", e.SelectedText(), "a click without dragging clears it")
}

func TestEntry_DragOutsideSelectionSelects(t *testing.T) {
	entries, _ := showEntries(t, "hello world")
	e := entries[0]
	selectText(e, 6, 11)

	ev := &fyne.DragEvent{}
	ev.Position = insideChar(e, 1)
	assert.Nil(t, e.DragStarted(ev))
}

func TestEntry_DragFromPasswordRejected(t *testing.T) {
	entries, _ := showEntries(t, "secret")
	e := entries[0]
	e.Password = true
	selectText(e, 0, 6)

	ev := &fyne.DragEvent{}
	ev.Position = insideChar(e, 2)
	assert.Nil(t, e.DragStarted(ev))
}

func TestEntry_DropReplacesNothing(t *testing.T) {
	entries, c := showEntries(t, "abcdef")
	e := entries[0]
	selectText(e, 1, 2) // "b"

	test.Drop(c, abs(c, e, textPosFor(e, 0, 5)), (&fyne.DragContent{Text: "XY"}).AsData())
	assert.Equal(t, "abcdeXYf", e.Text, "the selection is not part of the drop")
}

func TestEntry_DropWithinEntry(t *testing.T) {
	for name, tc := range map[string]struct {
		mods fyne.KeyModifier
		to   int
		want string
	}{
		"copy after":      {0, 5, "abcdebcf"},
		"move after":      {moveModifier(), 5, "adebcf"},
		"move before":     {moveModifier(), 0, "bcadef"},
		"onto itself":     {moveModifier(), 2, "abcdef"},
		"copy onto start": {0, 0, "bcabcdef"},
	} {
		t.Run(name, func(t *testing.T) {
			entries, c := showEntries(t, "abcdef")
			e := entries[0]
			selectText(e, 1, 3) // "bc"

			to := textPosFor(e, 0, tc.to)
			if tc.to == 2 {
				to = insideChar(e, 1)
			}
			test.DragAndDropWithModifier(c, abs(c, e, insideChar(e, 1)), abs(c, e, to), tc.mods)
			assert.Equal(t, tc.want, e.Text)
		})
	}
}

func TestEntry_DropRejected(t *testing.T) {
	entries, c := showEntries(t, "abc")
	e := entries[0]
	pos := abs(c, e, textPosFor(e, 0, 1))

	files := (&fyne.DragContent{URIs: []fyne.URI{storage.NewFileURI("/tmp/a.txt")}}).AsData()
	assert.False(t, test.DragOver(c, pos, files), "files are left to Window.SetOnDropped")
	link := (&fyne.DragContent{Text: "https://fyne.io", URIs: []fyne.URI{storage.NewFileURI("/tmp/a.txt")}}).AsData()
	assert.False(t, test.DragOver(c, pos, link))

	e.Disable()
	assert.False(t, test.DragOver(c, pos, (&fyne.DragContent{Text: "x"}).AsData()))
	assert.Equal(t, fyne.DragNone, test.Drop(c, pos, (&fyne.DragContent{Text: "x"}).AsData()))
	assert.Equal(t, "abc", e.Text)
}

func TestEntry_DropSingleLine(t *testing.T) {
	entries, c := showEntries(t, "")
	e := entries[0]
	test.Drop(c, abs(c, e, fyne.NewPos(10, 10)), (&fyne.DragContent{Text: "one\r\ntwo\nthree"}).AsData())
	assert.Equal(t, "one two three", e.Text)
}

func TestEntry_DropHoverMovesCaretAndRestores(t *testing.T) {
	entries, _ := showEntries(t, "abcdef")
	e := entries[0]
	e.CursorColumn = 1

	ev := &fyne.DropEvent{Data: (&fyne.DragContent{Text: "x"}).AsData()}
	ev.Position = textPosFor(e, 0, 4)
	assert.True(t, e.DragEntered(ev))
	e.DragMoved(ev)
	assert.Equal(t, 4, e.CursorColumn, "the caret shows the insertion point")
	e.DragExited()
	assert.Equal(t, 1, e.CursorColumn)
}

func TestLabel_DragSelection(t *testing.T) {
	l := NewLabel("hello world")
	l.Selectable = true
	w := test.NewWindow(l)
	t.Cleanup(w.Close)
	w.SetPadded(false)
	w.Resize(fyne.NewSize(300, 50))

	l.selection.cursorRow, l.selection.cursorColumn = 0, 11
	l.selection.selectRow, l.selection.selectColumn = 0, 6
	l.selection.selecting = true

	from := textPosForSel(&l.selection.selectable, 0, 8)
	press := &desktop.MouseEvent{Button: desktop.MouseButtonPrimary}
	press.Position = from
	l.selection.MouseDown(press)

	ev := &fyne.DragEvent{}
	ev.Position = from
	content := l.DragStarted(ev)
	if assert.NotNil(t, content, "the selection survived the press") {
		assert.Equal(t, "world", content.Text)
		assert.Equal(t, fyne.DragCopy, content.Actions, "labels are only copied")
	}
	l.selection.MouseUp(press)
	assert.Equal(t, "world", l.SelectedText(), "the selection is kept after the drag")
}

func TestLabel_NotSelectableNoDrag(t *testing.T) {
	l := NewLabel("hello")
	w := test.NewWindow(l)
	t.Cleanup(w.Close)

	assert.Nil(t, l.DragStarted(&fyne.DragEvent{}))
}

func TestEntry_PasswordDragSelectsFromPress(t *testing.T) {
	entries, _ := showEntries(t, "hello world")
	e := entries[0]
	e.Password = true
	selectText(e, 0, 11)

	press := &desktop.MouseEvent{Button: desktop.MouseButtonPrimary}
	press.Position = insideChar(e, 2)
	e.MouseDown(press)
	ev := &fyne.DragEvent{Dragged: fyne.NewDelta(20, 0)}
	ev.Position = press.Position.AddXY(20, 0)
	assert.Nil(t, e.DragStarted(ev), "a password is never dragged out")
	e.Dragged(ev)
	e.DragEnd()

	assert.False(t, e.sel.pressInSelection)
	_, pressCol := e.sel.getRowCol(press.Position)
	start, _ := e.sel.selection()
	assert.Equal(t, pressCol, start, "the selection starts at the press, not the old anchor")
	assert.NotZero(t, start)
}

func TestEntry_SecondaryClickKeepsSelection(t *testing.T) {
	entries, _ := showEntries(t, "hello world")
	e := entries[0]
	selectText(e, 0, 5)

	ev := &desktop.MouseEvent{Button: desktop.MouseButtonSecondary}
	ev.Position = insideChar(e, 2)
	e.MouseDown(ev)
	e.MouseUp(ev)
	assert.Equal(t, "hello", e.SelectedText())
}
