//go:build (linux || freebsd || openbsd || netbsd) && !wasm && !test_web_driver && !no_native_dnd && (wayland || !x11)

package glfw

import (
	"image"
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/internal/dnd"
	"github.com/stretchr/testify/assert"
)

func TestWayland_Actions(t *testing.T) {
	assert.Equal(t, uint32(wlActionCopy), toWlAction(fyne.DragCopy))
	assert.Equal(t, uint32(wlActionMove), toWlAction(fyne.DragMove))
	assert.Equal(t, uint32(wlActionCopy), toWlAction(fyne.DragLink), "Wayland has no link action")
	assert.Equal(t, uint32(wlActionNone), toWlAction(fyne.DragNone))

	assert.Equal(t, uint32(wlActionCopy|wlActionMove), toWlActions(fyne.DragCopy|fyne.DragMove|fyne.DragLink))
	assert.Equal(t, fyne.DragCopy|fyne.DragMove, fromWlActions(wlActionCopy|wlActionMove|4)) // 4 is ask
	assert.Equal(t, fyne.DragNone, fromWlActions(wlActionNone))
}

func TestWayland_Formats(t *testing.T) {
	content := &fyne.DragContent{Text: "hi", Custom: map[string][]byte{"application/x-a": {1}}}
	drag := &dragOut{content: content, data: content.AsData()}

	got := map[string]string{}
	var order []string
	for _, f := range wlFormats(drag) {
		got[f.mime] = string(f.data)
		order = append(order, f.mime)
	}
	assert.Equal(t, []string{"text/plain;charset=utf-8", "text/plain", "UTF8_STRING", "TEXT", "application/x-a", dnd.SessionType()}, order)
	assert.Equal(t, "hi", got["UTF8_STRING"])
	assert.Equal(t, "\x01", got["application/x-a"])
}

func TestWayland_ARGBPixels(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.Set(0, 0, color.NRGBA{R: 0xff, A: 0xff})
	img.Set(1, 0, color.NRGBA{B: 0xff, A: 0x80})

	px := argbPixels(img)
	assert.Equal(t, []byte{0, 0, 0xff, 0xff}, px[:4], "little endian ARGB is B, G, R, A")
	assert.Equal(t, byte(0x80), px[4], "premultiplied blue")
	assert.Equal(t, byte(0x80), px[7])
}

func TestPreviewPixels_Scales(t *testing.T) {
	img := previewPixels(image.NewRGBA(image.Rect(0, 0, 400, 100)), 128)
	assert.Equal(t, image.Rect(0, 0, 128, 32), img.Rect)
	assert.Nil(t, previewPixels(nil, 128))
}
