//go:build (linux || freebsd || openbsd || netbsd) && !wasm && !test_web_driver && !no_native_dnd && (wayland || !x11)

package glfw

/*
#cgo linux LDFLAGS: -lwayland-client
#cgo freebsd openbsd netbsd pkg-config: wayland-client

#include <stdlib.h>
#include "dnd_wayland.h"
*/
import "C"

import (
	"errors"
	"image"
	"unsafe"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/internal/build"
	"fyne.io/fyne/v2/internal/dnd"
	"fyne.io/fyne/v2/internal/scale"

	"github.com/go-gl/glfw/v3.4/glfw"
)

// Wayland drag actions (wl_data_device_manager.dnd_action).
const (
	wlActionNone = 0
	wlActionCopy = 1
	wlActionMove = 2
)

// waylandDnd integrates with drag and drop on Wayland through the core
// wl_data_device protocol. While it is attached GLFW's own data device only
// handles the clipboard, see dnd_wayland.c.
type waylandDnd struct {
	ready   bool
	windows map[uintptr]*window // wl_surface to window

	in       *dnd.LazyData // content of a drag from another application
	dragging *dragOut      // our drag, owned by the compositor
}

var wlDnd = &waylandDnd{windows: map[uintptr]*window{}}

func init() {
	dndBackends = append(dndBackends, wlDnd)
}

func (*waylandDnd) supports() bool {
	return build.IsWayland
}

func (b *waylandDnd) attach(w *window) error {
	view := w.view()
	if view == nil {
		return errors.New("no native window")
	}
	if !b.ready {
		display := glfwWaylandDisplay()
		if display == nil {
			return errors.New("no Wayland display")
		}
		switch C.fyneWlInit(display) {
		case 0:
		case 1:
			fyne.LogError("Could not share the Wayland data device with GLFW, drags may end early or the clipboard may not update", nil)
		default:
			return errors.New("the compositor offers no data device")
		}
		b.ready = true
	}

	surface := unsafe.Pointer(view.GetWaylandWindow())
	if surface == nil {
		return errors.New("no Wayland surface")
	}
	w.dndSurface = surface
	b.windows[uintptr(surface)] = w
	return nil
}

func (b *waylandDnd) detach(w *window) {
	delete(b.windows, uintptr(w.dndSurface))
	w.dndSurface = nil
}

func (b *waylandDnd) shutdown() {
	if b.ready {
		C.fyneWlShutdown()
		b.ready = false
	}
}

// -- drags into our windows, called on the main thread while GLFW polls --

func (b *waylandDnd) window(surface C.uintptr_t) *window {
	return b.windows[uintptr(surface)]
}

func (w *window) wlPosition(x, y C.double) fyne.Position {
	return fyne.NewPos(scale.ToFyneCoordinate(w.canvas, int(x)), scale.ToFyneCoordinate(w.canvas, int(y)))
}

//export fyneWlEnter
func fyneWlEnter(surface C.uintptr_t, x, y C.double, types **C.char, count C.int, sourceActions C.uint32_t) C.uint32_t {
	w := wlDnd.window(surface)
	if w == nil {
		return wlActionNone
	}

	names := make([]string, int(count))
	for i, t := range unsafe.Slice(types, int(count)) {
		names[i] = C.GoString(t)
	}

	var data fyne.DragData
	allowed := fromWlActions(uint32(sourceActions))
	if own, ownAllowed := w.driver.ownDragData(names); own != nil {
		data, allowed = own, ownAllowed // our own drag, use the content directly
		wlDnd.in = nil
	} else {
		wlDnd.in = dnd.NewLazyData(dnd.NormalizeTypes(names), wlFetch)
		data = wlDnd.in
	}
	return C.uint32_t(toWlAction(w.dndEnter(w.wlPosition(x, y), data, allowed, w.driver.currentKeyModifiers)))
}

//export fyneWlMotion
func fyneWlMotion(surface C.uintptr_t, x, y C.double) C.uint32_t {
	w := wlDnd.window(surface)
	if w == nil {
		return wlActionNone
	}
	return C.uint32_t(toWlAction(w.dndUpdate(w.wlPosition(x, y), w.driver.currentKeyModifiers)))
}

//export fyneWlPointerEnter
func fyneWlPointerEnter(surface C.uintptr_t, x, y C.double) {
	if w := wlDnd.window(surface); w != nil && w.viewport != nil {
		w.mouseMoved(w.viewport, float64(x), float64(y))
	}
}

//export fyneWlActionsChanged
func fyneWlActionsChanged(surface C.uintptr_t, sourceActions C.uint32_t) {
	if w := wlDnd.window(surface); w != nil && w.dndIn != nil && wlDnd.in != nil {
		w.dndIn.SetAllowed(fromWlActions(uint32(sourceActions)))
	}
}

//export fyneWlLeave
func fyneWlLeave(surface C.uintptr_t) {
	if w := wlDnd.window(surface); w != nil {
		w.dndLeave()
	}
	wlDnd.endIncoming()
}

//export fyneWlDrop
func fyneWlDrop(surface C.uintptr_t, action C.uint32_t) C.int {
	defer wlDnd.endIncoming()
	w := wlDnd.window(surface)
	if w == nil || w.dndIn == nil {
		return 0
	}

	if chosen := fromWlActions(uint32(action)); chosen != fyne.DragNone {
		w.dndIn.SetAllowed(chosen) // the compositor negotiated this action
	}
	_, handled := w.dndDrop(w.dndPos, w.driver.currentKeyModifiers)
	if handled {
		return 1
	}
	return 0
}

func (b *waylandDnd) endIncoming() {
	if b.in != nil {
		b.in.Invalidate()
		b.in = nil
	}
}

func wlFetch(mime string) []byte {
	cMime := C.CString(mime)
	defer C.free(unsafe.Pointer(cMime))

	var size C.size_t
	buf := C.fyneWlReceive(cMime, &size)
	if buf == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(buf))
	return C.GoBytes(unsafe.Pointer(buf), C.int(size))
}

// -- drags from our windows --

func (b *waylandDnd) startDrag(w *window, drag *dragOut) bool {
	if w.dndSurface == nil || b.dragging != nil {
		return false
	}

	formats := wlFormats(drag)
	count := len(formats)
	mimes := C.malloc(C.size_t(count) * C.size_t(unsafe.Sizeof(uintptr(0))))
	datas := C.malloc(C.size_t(count) * C.size_t(unsafe.Sizeof(uintptr(0))))
	lens := C.malloc(C.size_t(count) * C.size_t(unsafe.Sizeof(C.size_t(0))))
	defer C.free(mimes)
	defer C.free(datas)
	defer C.free(lens)

	cMimes := unsafe.Slice((**C.char)(mimes), count)
	cDatas := unsafe.Slice((**C.uchar)(datas), count)
	cLens := unsafe.Slice((*C.size_t)(lens), count)
	for i, f := range formats {
		cMimes[i] = C.CString(f.mime)
		cDatas[i] = (*C.uchar)(C.CBytes(f.data))
		cLens[i] = C.size_t(len(f.data))
	}
	defer func() {
		for i := range formats {
			C.free(unsafe.Pointer(cMimes[i]))
			C.free(unsafe.Pointer(cDatas[i]))
		}
	}()

	var icon unsafe.Pointer
	iconW, iconH := 0, 0
	if img := previewPixels(drag.content.Preview, 128); img != nil {
		iconW, iconH = img.Rect.Dx(), img.Rect.Dy()
		icon = C.CBytes(argbPixels(img))
		defer C.free(icon)
	}

	if C.fyneWlStartDrag(w.dndSurface, C.int(count), (**C.char)(mimes), (**C.uchar)(datas),
		(*C.size_t)(lens), C.uint32_t(toWlActions(drag.allowed)), (*C.uchar)(icon), C.int(iconW), C.int(iconH)) != 0 {
		return false
	}
	b.dragging = drag
	return true
}

func (b *waylandDnd) cancelDrag(drag *dragOut) bool {
	if b.dragging == drag {
		b.dragging = nil
		C.fyneWlFinishDrag()
	}
	return false // the drag is finished by the caller
}

//export fyneWlDragEnded
func fyneWlDragEnded(action C.uint32_t) {
	// Called on the data source thread, which the main thread joins when
	// cleaning up, so it must not wait for the main thread.
	runOnMainWithWait(func() {
		drag := wlDnd.dragging
		if drag == nil || drag.src.driver.drag != drag {
			return
		}
		wlDnd.dragging = nil
		C.fyneWlFinishDrag()
		drag.src.driver.finishDrag(fromWlActions(uint32(action)))
	}, false)
}

type wlFormat struct {
	mime string
	data []byte
}

// wlFormats lists the content of a drag in the formats offered on Wayland,
// including those XWayland maps to X11 targets.
func wlFormats(drag *dragOut) []wlFormat {
	var formats []wlFormat
	for _, t := range nativeTypes(drag) {
		if dnd.IsSessionType(t) {
			formats = append(formats, wlFormat{t, []byte{1}})
			continue
		}

		data := drag.data.Data(t)
		if t == fyne.MimeTypeText {
			for _, name := range []string{"text/plain;charset=utf-8", "text/plain", "UTF8_STRING", "TEXT"} {
				formats = append(formats, wlFormat{name, data})
			}
			continue
		}
		formats = append(formats, wlFormat{t, data})
	}
	return formats
}

func toWlAction(a fyne.DragAction) uint32 {
	switch a {
	case fyne.DragMove:
		return wlActionMove
	case fyne.DragCopy, fyne.DragLink:
		return wlActionCopy // Wayland has no link action
	}
	return wlActionNone
}

func toWlActions(mask fyne.DragAction) uint32 {
	var wl uint32
	if mask&(fyne.DragCopy|fyne.DragLink) != 0 {
		wl |= wlActionCopy
	}
	if mask&fyne.DragMove != 0 {
		wl |= wlActionMove
	}
	return wl
}

func fromWlActions(wl uint32) fyne.DragAction {
	var mask fyne.DragAction
	if wl&wlActionCopy != 0 {
		mask |= fyne.DragCopy
	}
	if wl&wlActionMove != 0 {
		mask |= fyne.DragMove
	}
	return mask
}

// argbPixels converts an image to premultiplied ARGB8888 in little endian
// byte order, as used by wl_shm.
func argbPixels(img *image.RGBA) []byte {
	b := img.Rect
	out := make([]byte, 0, b.Dx()*b.Dy()*4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			i := img.PixOffset(x, y)
			r, g, bl, a := img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3]
			out = append(out, bl, g, r, a) // image.RGBA is already premultiplied
		}
	}
	return out
}

func glfwWaylandDisplay() unsafe.Pointer {
	return unsafe.Pointer(glfw.GetWaylandDisplay())
}
