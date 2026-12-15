//go:build (linux || freebsd || openbsd || netbsd) && !wasm && !test_web_driver && !no_native_dnd && (x11 || !wayland)

package glfw

/*
#cgo linux LDFLAGS: -lX11 -lpthread
#cgo freebsd openbsd netbsd pkg-config: x11

#include <stdlib.h>
#include "dnd_x11.h"
*/
import "C"

import (
	"errors"
	"sync"
	"time"
	"unsafe"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/internal/build"
	"fyne.io/fyne/v2/internal/dnd"
	"fyne.io/fyne/v2/internal/scale"
)

// x11FinishTimeout is how long a drop onto another application may take
// before the drag is treated as finished.
const x11FinishTimeout = 5 * time.Second

// x11Dnd integrates with XDND on X11. Drags from our windows run in-process,
// as GLFW keeps reporting the pointer while the button is held, and become
// XDND drags over the windows of other applications.
type x11Dnd struct {
	ready   bool
	windows map[C.ulong]*window // X window to window
	xids    map[*window]C.ulong // window to X window

	// a drag over one of our windows from another application
	in        *dnd.LazyData
	inWindow  *window
	inAllowed fyne.DragAction

	// our drag, while it is over another application's window
	sourceBegun bool
	foreign     C.ulong
}

var x11 = &x11Dnd{windows: map[C.ulong]*window{}, xids: map[*window]C.ulong{}}

func init() {
	dndBackends = append(dndBackends, x11)
}

func (*x11Dnd) supports() bool {
	return !build.IsWayland
}

func (b *x11Dnd) attach(w *window) error {
	view := w.view()
	if view == nil {
		return errors.New("no native window")
	}
	if !b.ready {
		if C.fyneX11Init() != 0 {
			return errors.New("could not connect to the X server")
		}
		b.ready = true
	}

	xid := C.ulong(view.GetX11Window())
	if xid == 0 || C.fyneX11Attach(xid) != 0 {
		return errors.New("could not register the window for drops")
	}
	b.xids[w] = xid
	b.windows[xid] = w
	return nil
}

func (b *x11Dnd) detach(w *window) {
	xid := b.xids[w]
	if b.inWindow == w {
		b.endIncoming()
	}
	delete(b.windows, xid)
	delete(b.xids, w)
	C.fyneX11Detach(xid)
}

func (b *x11Dnd) shutdown() {
	if b.ready {
		C.fyneX11Shutdown()
		b.ready = false
	}
}

// startDrag keeps drags in-process, see route.
func (*x11Dnd) startDrag(*window, *dragOut) bool {
	return false
}

func (*x11Dnd) cancelDrag(*dragOut) bool {
	return false
}

// -- drags from other applications, posted to the main thread by the X thread --

func (b *x11Dnd) endIncoming() {
	if b.in != nil {
		b.in.Invalidate()
	}
	b.in, b.inWindow = nil, nil
}

//export fyneX11GoEnter
func fyneX11GoEnter(xid C.ulong, types **C.char, count C.int) {
	names := make([]string, int(count))
	for i, t := range unsafe.Slice(types, int(count)) {
		names[i] = C.GoString(t)
	}
	runOnMainWithWait(func() {
		w := x11.windows[xid]
		if w == nil {
			return
		}
		x11.endIncoming()
		x11.inWindow = w
		x11.in = dnd.NewLazyData(dnd.NormalizeTypes(names), func(native string) []byte {
			cTarget := C.CString(native)
			defer C.free(unsafe.Pointer(cTarget))
			var size C.size_t
			buf := C.fyneX11Fetch(xid, cTarget, &size)
			if buf == nil {
				return nil
			}
			defer C.free(unsafe.Pointer(buf))
			return C.GoBytes(unsafe.Pointer(buf), C.int(size))
		})
		w.dndLeave() // a new drag, positions follow
	}, false)
}

//export fyneX11GoPosition
func fyneX11GoPosition(xid C.ulong, rootX, rootY C.int, action C.ulong) {
	runOnMainWithWait(func() {
		w := x11.windows[xid]
		if w == nil || x11.inWindow != w || x11.in == nil {
			C.fyneX11Status(xid, 0)
			return
		}

		var x, y C.int
		C.fyneX11ToWindow(xid, rootX, rootY, &x, &y)
		pos := fyne.NewPos(scale.ToFyneCoordinate(w.canvas, int(x)), scale.ToFyneCoordinate(w.canvas, int(y)))

		// The source applied the modifier keys to choose the action. A copy is
		// always allowed, so a target can take one instead.
		requested := fromX11Action(action)
		allowed := requested | fyne.DragCopy
		var accepted fyne.DragAction
		if w.dndIn == nil {
			x11.inAllowed = allowed
			accepted = w.dndEnter(pos, x11.in, allowed, requested, 0)
		} else {
			if allowed != x11.inAllowed {
				x11.inAllowed = allowed
				w.dndIn.SetAllowed(allowed)
				w.dndIn.SetRequested(requested)
			}
			accepted = w.dndUpdate(pos, 0)
		}
		C.fyneX11Status(xid, toX11Action(accepted))
	}, false)
}

//export fyneX11GoLeave
func fyneX11GoLeave(xid C.ulong) {
	runOnMainWithWait(func() {
		if w := x11.windows[xid]; w != nil && x11.inWindow == w {
			w.dndLeave()
			x11.endIncoming()
		}
	}, false)
}

//export fyneX11GoDrop
func fyneX11GoDrop(xid C.ulong) {
	runOnMainWithWait(func() {
		w := x11.windows[xid]
		if w == nil || x11.inWindow != w || w.dndIn == nil {
			C.fyneX11Finished(xid, 0, 0)
			x11.endIncoming()
			return
		}

		action, handled := w.dndDrop(w.dndPos, 0)
		x11.endIncoming()
		if handled {
			C.fyneX11Finished(xid, 1, toX11Action(action))
		} else {
			C.fyneX11Finished(xid, 0, 0)
		}
	}, false)
}

// -- drags from our windows to other applications --

// route finds the window under the pointer: one of ours, or another
// application's, which then receives the drag as an XDND source.
func (b *x11Dnd) route(drag *dragOut, src *window, pos fyne.Position, mods fyne.KeyModifier) (*window, fyne.Position) {
	srcXID := b.xids[src]
	if srcXID == 0 {
		return src.routeDndTarget(pos)
	}

	var rootX, rootY C.int
	C.fyneX11ToRoot(srcXID, C.int(scale.ToScreenCoordinate(src.canvas, pos.X)),
		C.int(scale.ToScreenCoordinate(src.canvas, pos.Y)), &rootX, &rootY)

	var version C.int
	var proxy C.ulong
	target := C.fyneX11SourceTarget(rootX, rootY, &version, &proxy)
	if own := b.windows[target]; own != nil {
		b.moveForeign(drag, 0, 0, 0, rootX, rootY, mods)
		var x, y C.int
		C.fyneX11ToWindow(target, rootX, rootY, &x, &y)
		return own, fyne.NewPos(scale.ToFyneCoordinate(own.canvas, int(x)), scale.ToFyneCoordinate(own.canvas, int(y)))
	}

	b.moveForeign(drag, target, proxy, version, rootX, rootY, mods)
	return nil, fyne.Position{}
}

func (b *x11Dnd) moveForeign(drag *dragOut, target, proxy C.ulong, version, rootX, rootY C.int, mods fyne.KeyModifier) {
	if target == 0 && b.foreign == 0 {
		return
	}
	if target != 0 && !b.sourceBegun {
		if !b.beginSource(drag) {
			return
		}
	}
	b.foreign = target
	action := toX11Action(dnd.NegotiateAction(drag.allowed, mods))
	C.fyneX11SourceMove(target, proxy, version, rootX, rootY, action)
}

// beginSource takes the XdndSelection with the content of the drag.
func (b *x11Dnd) beginSource(drag *dragOut) bool {
	formats := x11Formats(drag)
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

	b.sourceBegun = C.fyneX11SourceBegin(C.int(count), (**C.char)(names), (**C.uchar)(datas), (*C.size_t)(lens)) == 0
	return b.sourceBegun
}

var x11FinishTimer struct {
	sync.Mutex
	timer *time.Timer
}

func (b *x11Dnd) drop(drag *dragOut) bool {
	if b.foreign == 0 || C.fyneX11SourceDrop() != 0 {
		return false
	}

	accepted := fromX11Action(C.fyneX11SourceAction())
	x11FinishTimer.Lock()
	x11FinishTimer.timer = time.AfterFunc(x11FinishTimeout, func() {
		runOnMainWithWait(func() { b.sourceFinished(drag, accepted) }, false)
	})
	x11FinishTimer.Unlock()
	return true
}

func (b *x11Dnd) end(*dragOut) {
	x11FinishTimer.Lock()
	if x11FinishTimer.timer != nil {
		x11FinishTimer.timer.Stop()
		x11FinishTimer.timer = nil
	}
	x11FinishTimer.Unlock()

	if b.sourceBegun {
		C.fyneX11SourceEnd()
	}
	b.sourceBegun = false
	b.foreign = 0
}

func (b *x11Dnd) sourceFinished(drag *dragOut, action fyne.DragAction) {
	d := drag.src.driver
	if d.drag != drag {
		return
	}
	d.finishDrag(action)
}

//export fyneX11GoSourceFinished
func fyneX11GoSourceFinished(accepted C.int, action C.ulong) {
	runOnMainWithWait(func() {
		drag := (*dragOut)(nil)
		for _, w := range x11.windows {
			if w.driver.drag != nil {
				drag = w.driver.drag
				break
			}
		}
		if drag == nil || !drag.dropped {
			return
		}
		result := fyne.DragNone
		if accepted != 0 {
			result = fromX11Action(action)
			if result == fyne.DragNone {
				result = fyne.DragCopy
			}
		}
		x11.sourceFinished(drag, result)
	}, false)
}

// x11Formats lists the content of a drag as X11 selection targets.
func x11Formats(drag *dragOut) []dnd.Format {
	var formats []dnd.Format
	for _, t := range nativeTypes(drag) {
		if dnd.IsSessionType(t) {
			formats = append(formats, dnd.Format{Name: t, Data: []byte{1}})
			continue
		}
		data := drag.data.Data(t)
		if t == fyne.MimeTypeText {
			for _, name := range []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "TEXT"} {
				formats = append(formats, dnd.Format{Name: name, Data: data})
			}
			if latin1, ok := toLatin1(data); ok {
				formats = append(formats, dnd.Format{Name: "STRING", Data: latin1})
			}
			continue
		}
		formats = append(formats, dnd.Format{Name: t, Data: data})
	}
	return formats
}

// toLatin1 encodes UTF-8 text as ISO 8859-1 for the STRING target, if it can.
func toLatin1(utf8 []byte) ([]byte, bool) {
	out := make([]byte, 0, len(utf8))
	for _, r := range string(utf8) {
		if r > 0xff {
			return nil, false
		}
		out = append(out, byte(r))
	}
	return out, true
}

var x11Actions struct {
	once             sync.Once
	copy, move, link C.ulong
}

func x11ActionAtoms() (copyAtom, move, link C.ulong) {
	x11Actions.once.Do(func() {
		x11Actions.copy = x11Atom("XdndActionCopy")
		x11Actions.move = x11Atom("XdndActionMove")
		x11Actions.link = x11Atom("XdndActionLink")
	})
	return x11Actions.copy, x11Actions.move, x11Actions.link
}

func x11Atom(name string) C.ulong {
	cName := C.CString(name)
	defer C.free(unsafe.Pointer(cName))
	return C.fyneX11Atom(cName)
}

func toX11Action(a fyne.DragAction) C.ulong {
	copyAtom, move, link := x11ActionAtoms()
	switch a {
	case fyne.DragCopy:
		return copyAtom
	case fyne.DragMove:
		return move
	case fyne.DragLink:
		return link
	}
	return 0
}

func fromX11Action(atom C.ulong) fyne.DragAction {
	if atom == 0 {
		return fyne.DragNone
	}
	copyAtom, move, link := x11ActionAtoms()
	switch atom {
	case copyAtom:
		return fyne.DragCopy
	case move:
		return fyne.DragMove
	case link:
		return fyne.DragLink
	}
	return fyne.DragCopy // ask, private: copy is always possible
}
