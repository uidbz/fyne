package glfw

import (
	"image"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
)

// maxPreviewDimension bounds the size of the preview shown next to the
// pointer while dragging, in canvas units.
const maxPreviewDimension = float32(160)

// previewOffset places the preview below and right of the pointer.
var previewOffset = fyne.NewPos(12, 12)

// dragPreview is drawn next to the pointer during an in-process drag. It is
// made of canvas primitives painted directly by the window it is over, so it
// takes no part in layout or hit testing.
type dragPreview struct {
	objects []fyne.CanvasObject // positioned relative to the preview's top left
	size    fyne.Size

	on  *window // window currently drawing the preview, nil when hidden
	pos fyne.Position
}

// newDragPreview builds the preview for the content: its Preview image if
// set, otherwise a short summary of the text or file names. It returns nil
// when there is nothing to show.
func newDragPreview(c *fyne.DragContent) *dragPreview {
	if c.Preview != nil {
		return imagePreview(c.Preview)
	}

	summary := c.Text
	if summary == "" && len(c.URIs) > 0 {
		names := make([]string, 0, len(c.URIs))
		for _, u := range c.URIs {
			if u != nil {
				names = append(names, u.Name())
			}
		}
		summary = strings.Join(names, ", ")
	}
	if summary == "" {
		return nil
	}
	return textPreview(oneLine(summary))
}

func imagePreview(img image.Image) *dragPreview {
	b := img.Bounds()
	w, h := float32(b.Dx()), float32(b.Dy())
	if w <= 0 || h <= 0 {
		return nil
	}

	factor := float32(1)
	if m := max(w, h); m > maxPreviewDimension {
		factor = maxPreviewDimension / m
	}

	size := fyne.NewSize(w*factor, h*factor)
	obj := canvas.NewImageFromImage(img)
	obj.FillMode = canvas.ImageFillStretch
	obj.Resize(size)
	return &dragPreview{objects: []fyne.CanvasObject{obj}, size: size}
}

func textPreview(summary string) *dragPreview {
	pad := theme.InnerPadding() / 2
	text := canvas.NewText(summary, theme.Color(theme.ColorNameForeground))
	text.TextStyle = fyne.TextStyle{Italic: true}
	textSize := text.MinSize()
	if textSize.Width > maxPreviewDimension-pad*2 {
		textSize.Width = maxPreviewDimension - pad*2
	}
	text.Resize(textSize)
	text.Move(fyne.NewPos(pad, pad))

	size := textSize.Add(fyne.NewSquareSize(pad * 2))
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameOverlayBackground))
	bg.StrokeColor = theme.Color(theme.ColorNameInputBorder)
	bg.StrokeWidth = 1
	bg.CornerRadius = theme.InputRadiusSize()
	bg.Resize(size)
	return &dragPreview{objects: []fyne.CanvasObject{bg, text}, size: size}
}

// show draws the preview on the given window next to pos, or hides it when
// w is nil. The previous window, if any, is repainted without it.
func (p *dragPreview) show(w *window, pos fyne.Position) {
	if p == nil {
		return
	}
	if p.on != nil && p.on != w {
		p.on.canvas.dragPreview = nil
		p.on.canvas.SetDirty()
	}
	p.on, p.pos = w, pos.Add(previewOffset)
	if w != nil {
		w.canvas.dragPreview = p
		w.canvas.SetDirty()
	}
}

// paint draws the preview, kept inside the canvas of the given size.
func (p *dragPreview) paint(c *glCanvas, size fyne.Size) {
	pos := p.pos
	pos.X = max(0, min(pos.X, size.Width-p.size.Width))
	pos.Y = max(0, min(pos.Y, size.Height-p.size.Height))
	for _, o := range p.objects {
		c.Painter().Paint(o, pos.Add(o.Position()), size, nil)
	}
}

// oneLine collapses the summary to a short single line for the preview.
func oneLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	const maxChars = 30
	if r := []rune(s); len(r) > maxChars {
		return string(r[:maxChars]) + "…"
	}
	return s
}

// previewPixels scales a preview image down to at most maxPixels in either
// dimension for a native drag icon. It returns nil when there is no preview.
func previewPixels(img image.Image, maxPixels int) *image.RGBA {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil
	}

	ratio := 1.0
	if m := max(b.Dx(), b.Dy()); m > maxPixels {
		ratio = float64(maxPixels) / float64(m)
	}
	w, h := max(1, int(float64(b.Dx())*ratio)), max(1, int(float64(b.Dy())*ratio))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := b.Min.Y + min(b.Dy()-1, int(float64(y)/ratio))
		for x := 0; x < w; x++ {
			sx := b.Min.X + min(b.Dx()-1, int(float64(x)/ratio))
			dst.Set(x, y, img.At(sx, sy))
		}
	}
	return dst
}
