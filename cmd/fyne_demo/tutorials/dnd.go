package tutorials

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// dndZone is a widget that accepts drops of particular MIME types. It is
// highlighted while a compatible drag is over it and can show a marker
// following the pointer, as a list would show where an item will be inserted.
type dndZone struct {
	widget.BaseWidget
	name       string
	types      []string // accepted types, "*" accepts anything
	showMarker bool
	onDrop     func(*fyne.DropEvent)

	bg     *canvas.Rectangle
	marker *canvas.Rectangle
}

func newDndZone(name string, types []string, showMarker bool, onDrop func(*fyne.DropEvent)) *dndZone {
	z := &dndZone{name: name, types: types, showMarker: showMarker, onDrop: onDrop}
	z.ExtendBaseWidget(z)
	return z
}

func (z *dndZone) CreateRenderer() fyne.WidgetRenderer {
	z.bg = canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
	z.bg.StrokeColor = theme.Color(theme.ColorNameInputBorder)
	z.bg.StrokeWidth = 1
	z.bg.CornerRadius = theme.InputRadiusSize()

	z.marker = canvas.NewRectangle(theme.Color(theme.ColorNamePrimary))
	z.marker.Hide()

	label := widget.NewLabel(z.name)
	label.Alignment = fyne.TextAlignCenter
	label.Wrapping = fyne.TextWrapWord

	return widget.NewSimpleRenderer(container.NewStack(z.bg, container.NewCenter(label), container.NewWithoutLayout(z.marker)))
}

func (z *dndZone) MinSize() fyne.Size {
	return z.BaseWidget.MinSize().Max(fyne.NewSize(160, 110))
}

func (z *dndZone) DragEntered(ev *fyne.DropEvent) bool {
	offered := ev.Data.Types()
	for _, t := range z.types {
		if t == "*" || slices.Contains(offered, t) {
			z.setHover(true)
			return true
		}
	}
	return false
}

func (z *dndZone) DragMoved(ev *fyne.DropEvent) {
	if !z.showMarker || z.marker == nil {
		return
	}
	z.marker.Resize(fyne.NewSize(z.Size().Width-theme.Padding()*2, 2))
	z.marker.Move(fyne.NewPos(theme.Padding(), ev.Position.Y))
	z.marker.Show()
}

func (z *dndZone) DragExited() {
	z.setHover(false)
}

func (z *dndZone) Dropped(ev *fyne.DropEvent) {
	z.setHover(false)
	z.onDrop(ev)
}

func (z *dndZone) setHover(hover bool) {
	if z.bg == nil {
		return
	}
	if hover {
		z.bg.FillColor = theme.Color(theme.ColorNameSelection)
	} else {
		z.bg.FillColor = theme.Color(theme.ColorNameInputBackground)
		z.marker.Hide()
	}
	z.bg.Refresh()
}

// dndSource is a label that can be dragged to other widgets, windows or
// applications, reporting the outcome of each drag.
type dndSource struct {
	widget.Label
	content  func() *fyne.DragContent
	finished func(fyne.DragAction)
}

func newDndSource(text string, content func() *fyne.DragContent, finished func(fyne.DragAction)) *dndSource {
	s := &dndSource{content: content, finished: finished}
	s.Text = text
	s.Importance = widget.HighImportance
	s.ExtendBaseWidget(s)
	return s
}

func (s *dndSource) DragStarted(*fyne.DragEvent) *fyne.DragContent {
	return s.content()
}

func (s *dndSource) DragFinished(action fyne.DragAction) {
	s.finished(action)
}

// demoPreviewImage builds a simple gradient image used as drag preview.
func demoPreviewImage() image.Image {
	const size = 48
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for x := range size {
		for y := range size {
			img.Set(x, y, color.NRGBA{R: uint8(x * 5), G: uint8(y * 5), B: 0x80, A: 0xFF})
		}
	}
	return img
}

// demoFile writes a small text file to drag into other applications.
func demoFile() []fyne.URI {
	path := filepath.Join(os.TempDir(), "fyne-demo-dragged.txt")
	if err := os.WriteFile(path, []byte("Hello from fyne_demo!\n"), 0o644); err != nil {
		fyne.LogError("Could not create the file to drag", err)
		return nil
	}
	return []fyne.URI{storage.NewFileURI(path)}
}

func actionName(action fyne.DragAction) string {
	switch action {
	case fyne.DragCopy:
		return "copied"
	case fyne.DragMove:
		return "moved"
	case fyne.DragLink:
		return "linked"
	}
	return "cancelled"
}

func describeDrop(data fyne.DragData) string {
	var parts []string
	if t := data.Text(); t != "" {
		if r := []rune(t); len(r) > 60 {
			t = string(r[:60]) + "…"
		}
		parts = append(parts, fmt.Sprintf("text %q", t))
	}
	if uris := data.URIs(); len(uris) > 0 {
		names := make([]string, 0, len(uris))
		for _, u := range uris {
			names = append(names, u.Name())
		}
		parts = append(parts, "files: "+strings.Join(names, ", "))
	}
	for _, t := range data.Types() {
		if t != fyne.MimeTypeText && t != fyne.MimeTypeURIList {
			parts = append(parts, fmt.Sprintf("%s (%d bytes)", t, len(data.Data(t))))
		}
	}
	return strings.Join(parts, " | ")
}

func makeDndTab(_ fyne.Window) fyne.CanvasObject {
	log := widget.NewMultiLineEntry()
	log.Wrapping = fyne.TextWrapWord
	log.SetPlaceHolder("Drops and drag results are listed here")
	addLog := func(line string) {
		log.SetText(line + "\n" + log.Text)
	}
	showPreview := widget.NewCheck("Show a preview image while dragging", nil)

	dropped := func(zone string) func(*fyne.DropEvent) {
		return func(ev *fyne.DropEvent) {
			addLog(fmt.Sprintf("%s zone, %s: %s", zone, actionName(ev.Action), describeDrop(ev.Data)))
		}
	}
	zones := container.NewGridWithColumns(3,
		newDndZone("Drop files here", []string{fyne.MimeTypeURIList}, false, dropped("Files")),
		newDndZone("Drop text here", []string{fyne.MimeTypeText}, false, dropped("Text")),
		newDndZone("Drop anything here, a marker follows the pointer", []string{"*"}, true, dropped("Any")),
	)

	preview := func() image.Image {
		if showPreview.Checked {
			return demoPreviewImage()
		}
		return nil
	}
	finished := func(what string) func(fyne.DragAction) {
		return func(action fyne.DragAction) {
			addLog(fmt.Sprintf("Dragged %s: %s", what, actionName(action)))
		}
	}
	sources := container.NewGridWithColumns(3,
		newDndSource("Drag this text", func() *fyne.DragContent {
			return &fyne.DragContent{Text: "Hello from fyne_demo!", Preview: preview()}
		}, finished("text")),
		newDndSource("Drag a file", func() *fyne.DragContent {
			return &fyne.DragContent{URIs: demoFile(), Preview: preview()}
		}, finished("file")),
		newDndSource("Drag custom data", func() *fyne.DragContent {
			return &fyne.DragContent{
				Custom:  map[string][]byte{"application/x-fyne-demo": []byte("row-42-selected")},
				Actions: fyne.DragCopy | fyne.DragMove,
				Preview: preview(),
			}
		}, finished("custom data")),
	)

	entry := widget.NewEntry()
	entry.SetPlaceHolder("Entries accept dropped text, and their selection can be dragged")

	return container.NewBorder(
		container.NewVBox(
			widget.NewLabel("Drag the sources onto the zones, between windows, or to and from other applications."),
			sources, showPreview, entry,
		),
		nil, nil, nil,
		container.NewVSplit(zones, log),
	)
}
