//go:build windows && !no_native_dnd

package glfw

/*
#cgo LDFLAGS: -lole32 -loleaut32 -lshell32 -luuid -lgdi32

#include <stdlib.h>
#include "dnd_windows.h"
*/
import "C"

import (
	"errors"
	"unsafe"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/internal/dnd"
	"fyne.io/fyne/v2/internal/scale"
)

// windowsDnd integrates with OLE drag and drop. The DROPEFFECT values for
// copy, move and link are the same bits as fyne.DragAction.
type windowsDnd struct {
	ready   bool
	windows map[uintptr]*window // HWND to window
	hwnds   map[*window]uintptr // window to HWND

	in *dnd.LazyData // content of a drag from another application
}

var winDnd = &windowsDnd{windows: map[uintptr]*window{}, hwnds: map[*window]uintptr{}}

func init() {
	dndBackends = append(dndBackends, winDnd)
}

func (*windowsDnd) supports() bool {
	return true
}

func (b *windowsDnd) attach(w *window) error {
	view := w.view()
	if view == nil {
		return errors.New("no native window")
	}
	if !b.ready {
		if C.fyneWinInit() != 0 {
			return errors.New("OLE could not be initialised")
		}
		b.ready = true
	}

	hwnd := uintptr(unsafe.Pointer(view.GetWin32Window()))
	if hwnd == 0 || C.fyneWinAttach(C.uintptr_t(hwnd)) != 0 {
		return errors.New("could not register the window for drops")
	}
	b.hwnds[w] = hwnd
	b.windows[hwnd] = w
	return nil
}

func (b *windowsDnd) detach(w *window) {
	hwnd := b.hwnds[w]
	C.fyneWinDetach(C.uintptr_t(hwnd))
	delete(b.windows, hwnd)
	delete(b.hwnds, w)
}

func (b *windowsDnd) shutdown() {
	if b.ready {
		C.fyneWinShutdown()
		b.ready = false
	}
}

func (b *windowsDnd) endIncoming() {
	if b.in != nil {
		b.in.Invalidate()
		b.in = nil
	}
}

func (w *window) winPosition(x, y C.int32_t) fyne.Position {
	return fyne.NewPos(scale.ToFyneCoordinate(w.canvas, int(x)), scale.ToFyneCoordinate(w.canvas, int(y)))
}

func winModifiers(keys C.uint32_t) fyne.KeyModifier {
	const mkShift, mkControl, mkAlt = 0x4, 0x8, 0x20
	var mods fyne.KeyModifier
	if keys&mkShift != 0 {
		mods |= fyne.KeyModifierShift
	}
	if keys&mkControl != 0 {
		mods |= fyne.KeyModifierControl
	}
	if keys&mkAlt != 0 {
		mods |= fyne.KeyModifierAlt
	}
	return mods
}

func effectMask(effect C.uint32_t) fyne.DragAction {
	return fyne.DragAction(effect) & (fyne.DragCopy | fyne.DragMove | fyne.DragLink)
}

// -- drags over our windows, called on the main thread by OLE --

//export fyneWinEnter
func fyneWinEnter(hwnd C.uintptr_t, names **C.char, count C.int, allowed, keys C.uint32_t, x, y C.int32_t) C.uint32_t {
	w := winDnd.windows[uintptr(hwnd)]
	if w == nil {
		return 0
	}
	formats := make([]string, int(count))
	for i, n := range unsafe.Slice(names, int(count)) {
		formats[i] = C.GoString(n)
	}

	winDnd.endIncoming()
	var data fyne.DragData
	if own, _ := w.driver.ownDragData(formats); own != nil {
		data = own // our own drag, use the content directly
	} else {
		winDnd.in = dnd.NewLazyData(dnd.WindowsOffers(formats), func(format string) []byte {
			cFormat := C.CString(format)
			defer C.free(unsafe.Pointer(cFormat))
			var size C.size_t
			buf := C.fyneWinFetch(hwnd, cFormat, &size)
			if buf == nil {
				return nil
			}
			defer C.free(unsafe.Pointer(buf))
			return C.GoBytes(unsafe.Pointer(buf), C.int(size))
		})
		data = winDnd.in
	}
	return C.uint32_t(w.dndEnter(w.winPosition(x, y), data, effectMask(allowed), fyne.DragNone, winModifiers(keys)))
}

//export fyneWinOver
func fyneWinOver(hwnd C.uintptr_t, allowed, keys C.uint32_t, x, y C.int32_t) C.uint32_t {
	w := winDnd.windows[uintptr(hwnd)]
	if w == nil || w.dndIn == nil {
		return 0
	}
	if mask := effectMask(allowed); mask != fyne.DragNone && mask != w.dndIn.Allowed() {
		w.dndIn.SetAllowed(mask)
	}
	return C.uint32_t(w.dndUpdate(w.winPosition(x, y), winModifiers(keys)))
}

//export fyneWinLeave
func fyneWinLeave(hwnd C.uintptr_t) {
	if w := winDnd.windows[uintptr(hwnd)]; w != nil {
		w.dndLeave()
	}
	winDnd.endIncoming()
}

//export fyneWinDrop
func fyneWinDrop(hwnd C.uintptr_t, allowed, keys C.uint32_t, x, y C.int32_t) C.uint32_t {
	defer winDnd.endIncoming()
	w := winDnd.windows[uintptr(hwnd)]
	if w == nil || w.dndIn == nil {
		return 0
	}
	if mask := effectMask(allowed); mask != fyne.DragNone {
		w.dndIn.SetAllowed(mask)
	}
	action, handled := w.dndDrop(w.winPosition(x, y), winModifiers(keys))
	if !handled {
		return 0
	}
	return C.uint32_t(action)
}

// -- drags from our windows --

// startDrag runs DoDragDrop once the current input events are processed: it
// is a modal loop, which must not start inside a GLFW callback. Our windows
// are not repainted until the drag ends.
func (b *windowsDnd) startDrag(w *window, drag *dragOut) bool {
	d := w.driver
	d.runAfterEvents(func() {
		if d.drag != drag {
			return // cancelled before it started
		}
		if w.mouseButton&drag.button == 0 {
			// Released in the same batch of events: DoDragDrop would drop at
			// once onto whatever is under the pointer, the source itself.
			d.finishDrag(fyne.DragNone)
			return
		}
		d.finishDrag(b.doDragDrop(w, drag))
	})
	return true
}

func (*windowsDnd) cancelDrag(*dragOut) bool {
	return false // the modal loop ends with Escape by itself, before it starts we finish it
}

func (b *windowsDnd) doDragDrop(w *window, drag *dragOut) fyne.DragAction {
	formats := dnd.WindowsFormats(drag.data, nativeTypes(drag))
	count := len(formats)
	names := C.malloc(C.size_t(count) * C.size_t(unsafe.Sizeof(uintptr(0))))
	datas := C.malloc(C.size_t(count) * C.size_t(unsafe.Sizeof(uintptr(0))))
	lens := C.malloc(C.size_t(count) * C.size_t(unsafe.Sizeof(C.size_t(0))))
	defer C.free(names)
	defer C.free(datas)
	defer C.free(lens)

	cNames := unsafe.Slice((**C.char)(names), count)
	cDatas := unsafe.Slice((**C.uchar)(datas), count)
	cLens := unsafe.Slice((*C.size_t)(lens), count)
	for i, f := range formats {
		cNames[i] = C.CString(f.Name)
		cDatas[i] = (*C.uchar)(C.CBytes(f.Data))
		cLens[i] = C.size_t(len(f.Data))
	}
	defer func() {
		for i := range formats {
			C.free(unsafe.Pointer(cNames[i]))
			C.free(unsafe.Pointer(cDatas[i]))
		}
	}()

	var bgra unsafe.Pointer
	iw, ih := 0, 0
	if img := previewPixels(drag.content.Preview, 128); img != nil {
		iw, ih = img.Rect.Dx(), img.Rect.Dy()
		bgra = C.CBytes(argbPixels(img)) // BGRA byte order, premultiplied, top-down
		defer C.free(bgra)
	}

	effect := C.fyneWinDoDragDrop(C.int(count), (**C.char)(names), (**C.uchar)(datas), (*C.size_t)(lens),
		C.ulong(drag.allowed), (*C.uchar)(bgra), C.int(iw), C.int(ih), 0, 0)
	return effectMask(C.uint32_t(effect))
}

// runAfterEvents queues work for the main loop to run once the current batch
// of input events has been processed and drawn.
func (d *gLDriver) runAfterEvents(f func()) {
	d.afterEvents = append(d.afterEvents, f)
}
