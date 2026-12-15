package container_test

import (
	"image"
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/stretchr/testify/assert"
)

func TestClip_Refresh(t *testing.T) {
	hello := widget.NewLabel("Hello Fyne!")
	clip := container.NewClip(hello)
	clip.Resize(fyne.NewSize(28, 20))

	w := test.NewWindow(container.NewWithoutLayout(clip))
	w.Resize(fyne.NewSquareSize(50))

	clip.Content = canvas.NewRectangle(color.White)
	clip.Refresh()
	test.AssertImageMatches(t, "clip/rect.png", w.Canvas().Capture().(*image.NRGBA))

	clip.Content = &widget.Button{Text: "Bye", Importance: widget.HighImportance}
	clip.Refresh()
	test.AssertImageMatches(t, "clip/button.png", w.Canvas().Capture().(*image.NRGBA))
}

func TestClip(t *testing.T) {
	hello := widget.NewLabel("Hello Fyne!")
	clip := container.NewClip(hello)
	clip.Resize(fyne.NewSize(28, 20))

	w := test.NewWindow(container.NewWithoutLayout(clip))
	w.Resize(fyne.NewSquareSize(50))
	test.AssertImageMatches(t, "clip/text.png", w.Canvas().Capture().(*image.NRGBA))
}

func TestClip_NilContent(t *testing.T) {
	c := container.NewClip(nil)
	assert.NotPanics(t, func() {
		c.Resize(fyne.NewSize(10, 10))
		_ = c.MinSize()
		c.Refresh()
	})

	r := canvas.NewRectangle(color.Black)
	c.Content = r
	c.Refresh()
	assert.Equal(t, fyne.NewSize(10, 10), r.Size(), "content set later is laid out")
}
