# Drag and drop

This document describes the drag and drop support added for
[fyne-io/fyne#142](https://github.com/fyne-io/fyne/issues/142). With it, applications can:

- drag text, files and custom data between widgets, between windows of the app, and to
  and from other applications;
- accept or reject what is dragged over them, and show feedback while it is over them;
- choose between copy, move and link;
- keep working with the existing `Window.SetOnDropped` callback.

It is written for application developers first (sections 1 to 9). Sections 10 to 12 explain
how it works, for maintainers and for anyone reviewing it for upstream Fyne.

A complete example application is at [uidbz/fyne-dnd-demo](https://github.com/uidbz/fyne-dnd-demo),
and `fyne_demo` has a "Drag and Drop" tab.

**Contents**

1. [Quick start](#1-quick-start)
2. [Concepts](#2-concepts)
3. [The drag lifecycle](#3-the-drag-lifecycle)
4. [Content: types and data](#4-content-types-and-data)
5. [Actions: copy, move and link](#5-actions-copy-move-and-link)
6. [Window.SetOnDropped](#6-windowsetondropped)
7. [Built-in widgets](#7-built-in-widgets)
8. [Recipes](#8-recipes)
9. [Testing your widgets](#9-testing-your-widgets)
10. [Platform support](#10-platform-support)
11. [How it works](#11-how-it-works)
12. [Testing the native integrations](#12-testing-the-native-integrations)
13. [Troubleshooting](#13-troubleshooting)

---

## 1. Quick start

### A drop zone for files

```go
type fileDrop struct {
	widget.Label
}

func newFileDrop() *fileDrop {
	d := &fileDrop{}
	d.Text = "Drop files here"
	d.ExtendBaseWidget(d)
	return d
}

// DragEntered decides whether this widget accepts the drag.
func (d *fileDrop) DragEntered(ev *fyne.DropEvent) bool {
	return slices.Contains(ev.Data.Types(), fyne.MimeTypeURIList)
}

// Dropped receives the content.
func (d *fileDrop) Dropped(ev *fyne.DropEvent) {
	for _, u := range ev.Data.URIs() {
		fmt.Println("dropped", u)
	}
}
```

Put it in a window and drop files on it from a file manager.

### Something to drag out

```go
type dragText struct {
	widget.Label
}

func newDragText(text string) *dragText {
	d := &dragText{}
	d.Text = text
	d.ExtendBaseWidget(d)
	return d
}

// DragStarted is asked for the content when the user starts dragging the widget.
func (d *dragText) DragStarted(*fyne.DragEvent) *fyne.DragContent {
	return &fyne.DragContent{Text: d.Text}
}

// DragFinished reports what happened to it.
func (d *dragText) DragFinished(action fyne.DragAction) {
	fmt.Println("finished with action", action)
}
```

Drag the label onto the drop zone, into another window, or into a text editor or browser.

---

## 2. Concepts

All types are in the root `fyne` package.

| Type | Role |
|------|------|
| `DragSource` | Implemented by an object that can be dragged. It offers `*DragContent`. |
| `DropTarget` | Implemented by an object that can receive a drop. It accepts or rejects, then receives the content. |
| `DropHoverable` | Optional extension of `DropTarget`, for feedback while a drag is over the object. |
| `DragContent` | What a source offers: text, URIs, custom formats, the allowed actions and a preview image. |
| `DragData` | Read access to dragged content. It is the same for drags from this app and from others. |
| `DropEvent` | Passed to targets. It holds the position, the `DragData` and the negotiated `DragAction`. |
| `DragAction` | `DragCopy`, `DragMove`, `DragLink`, or `DragNone`. Combined as a bit mask for allowed actions. |

```go
type DragSource interface {
	DragStarted(*DragEvent) *DragContent // nil: no drag and drop for this gesture
	DragFinished(DragAction)             // DragNone: cancelled or rejected
}

type DropTarget interface {
	DragEntered(ev *DropEvent) bool // true: accept the drag
	Dropped(ev *DropEvent)          // the content is available during this call
}

type DropHoverable interface {
	DropTarget
	DragMoved(ev *DropEvent) // the pointer moved within an accepted target
	DragExited()             // the drag left without dropping here
}

type DragData interface {
	Types() []string             // offered MIME types
	Text() string                // "text/plain", or ""
	URIs() []URI                 // "text/uri-list", or nil
	Data(mimeType string) []byte // any offered type, or nil
}

type DragContent struct {
	Text    string            // offered as "text/plain" when set
	URIs    []URI             // offered as "text/uri-list" when set
	Custom  map[string][]byte // any other MIME types
	Actions DragAction        // allowed actions, zero means DragCopy
	Preview image.Image       // optional image next to the pointer
}

type DropEvent struct {
	PointEvent // Position (relative to the target) and AbsolutePosition (canvas)
	Data   DragData
	Action DragAction
}
```

The MIME type constants are `fyne.MimeTypeText` (`text/plain`), `fyne.MimeTypeURIList`
(`text/uri-list`) and `fyne.MimeTypeImagePNG` (`image/png`). Use any other MIME type in `Custom`,
for example `application/x-myapp-row`.

These interfaces work like `Tappable` and `Draggable`: implement them on your widget and Fyne
calls them. Nothing has to be registered.

---

## 3. The drag lifecycle

### Starting a drag

1. The user presses the primary mouse button (or touches the screen) and moves past the drag
   threshold.
2. Fyne looks for the topmost `DragSource` under the **press** position, not the current one.
3. If a `fyne.Draggable` *inside* that source is under the press, for example an Entry's scroll
   bar, the Draggable gets the gesture and no drag and drop starts.
4. Otherwise `DragStarted` is called, **once per gesture**:
   - it returns content: a drag and drop starts, and the gesture's `Draggable` events are
     not delivered;
   - it returns nil: the normal `Draggable` handling continues. This is how an Entry
     drag-selects text when the press is not on its selection.

The `DragEvent` passed to `DragStarted` describes the press: `Position` is relative to the
source, `AbsolutePosition` is on the canvas, and `Dragged` is the movement so far.

A widget that is both a `DragSource` and a `desktop.Mouseable` receives `MouseDown` at the
press, as usual, and `MouseUp` when the drag ends, before `DragFinished`.

### Over a target

For each target the pointer passes over:

```
DragEntered ── false ──> (rejected: not asked again until the pointer leaves it)
     │
    true
     │
     ├── DragMoved* (DropHoverable only, while it moves within the target)
     │
     ├── DragExited (DropHoverable only, the drag moved away or was cancelled)
     │
     └── Dropped    (the drop happened here: DragExited is not called)
```

- The topmost visible `DropTarget` under the pointer is asked, using the same hit test as taps.
  An overlay or popup above a target therefore blocks it.
- If the topmost target rejects, its parents are **not** asked.
- Moving onto another target exits the previous one first.
- `DragEntered` already receives the negotiated `Action`, so a target can accept based on it.

### Ending a drag

- **Drop:** the source gets `DragFinished` with the action the target performed.
- **Rejected or dropped where nothing accepts:** `DragFinished(fyne.DragNone)`.
- **Escape:** cancels the drag and calls `DragFinished(fyne.DragNone)`. The key is not
  delivered to widgets.
- **The source window closes:** the drag is cancelled.

`DragFinished` is called exactly once per started drag. After it, pointer handling is back to
normal: the next click is a tap.

All callbacks run on the Fyne main goroutine, like every other input event.

---

## 4. Content: types and data

### What a source offers

`DragContent.AsData()` presents the content as `DragData`. `Types()` lists `text/plain` if
`Text` is set, `text/uri-list` if `URIs` is set, then the `Custom` types in sorted order.
`Custom` entries for `text/plain` and `text/uri-list` are ignored: use the fields.

On the platforms, Fyne offers the content in the formats other applications expect:

| Fyne type | Wayland | X11 | Windows |
|-----------|---------|-----|---------|
| text | `text/plain;charset=utf-8`, `text/plain`, `UTF8_STRING`, `TEXT` | the same, plus `STRING` (Latin-1) when possible | `CF_UNICODETEXT`, plus `CF_TEXT` for ASCII |
| URIs | `text/uri-list` | `text/uri-list` | `CF_HDROP` (files), `UniformResourceLocatorW` (other URIs), `text/uri-list` |
| `image/png` | `image/png` | `image/png` | `PNG` |
| other MIME types | as named | as named | a registered format of that name |

### What a target receives

`DropEvent.Data` is always a `DragData`, whether the drag comes from this app or another one.
Formats from other applications are mapped back to the Fyne types. For example
`UTF8_STRING`, `text/plain;charset=utf-8`, `CF_UNICODETEXT` and `STRING` all become
`text/plain` (UTF-8), and `CF_HDROP` becomes `text/uri-list`.

**When is the data available?**

- `Types()` is available all the time, including in `DragEntered`. Decide from the types.
- `Text()`, `URIs()` and `Data()` return content **during `Dropped`**. Other applications provide
  data only when it is asked for at the drop, so reading it while hovering returns nothing.
- Data is fetched on first use and cached. Reading the same type twice does not ask the other
  application again.
- After `Dropped` returns, the data already read stays available. Data not read yet is no
  longer available: read what you need inside `Dropped`.
- Fetching waits at most 2 seconds for the other application. On timeout the accessor returns
  `""` or `nil`.

Drags between Fyne windows of the same process always use the content directly, without any
copying through the operating system.

### Private types of other Fyne applications

Native drags started by Fyne carry an extra private type, used to recognise drops onto the
app's own windows. It is never shown in `Types()`.

---

## 5. Actions: copy, move and link

A source lists the actions it allows in `DragContent.Actions`. The zero value means
`DragCopy`. The action used for a drop is negotiated from the allowed actions and the
modifier keys held:

| Platform | Shift | Ctrl | Ctrl+Shift | Option | Cmd |
|----------|-------|------|------------|--------|-----|
| Linux, BSD | move | copy | | | |
| Windows | move | copy | link | | |
| macOS | | | | copy | move |

- If the requested action is not allowed, the first allowed action is used, in the order copy,
  move, link.
- Where the source names the action (X11 sources apply the modifier keys themselves), that
  action is preferred.
- Wayland has no link action; a link is offered as a copy.

The target sees the result in `DropEvent.Action`. The source receives the performed action in
`DragFinished`. **On `DragMove` the source removes the content**: Fyne never deletes anything
itself.

---

## 6. Window.SetOnDropped

`Window.SetOnDropped(func(fyne.Position, []fyne.URI))` keeps working as before. It receives
**files no `DropTarget` accepted**:

- A window with a callback accepts drags that offer `text/uri-list`, even over parts of the
  window without a `DropTarget`.
- These drops are always a **copy**, or a link if the source does not allow copying. The callback
  cannot remove the source file, so it never asks for a move.
- When a `DropTarget` accepts the drop, the callback is not called.
- The position is in canvas coordinates.

Where there is no native integration (macOS for now), file drops come from GLFW. They are
offered to `DropTarget`s first, then to the callback. Hover feedback is not available there:
the target sees `DragEntered` and `Dropped` together at the drop.

---

## 7. Built-in widgets

### widget.Entry

- **Accepts dropped plain text** when it is enabled. The text is inserted where it is
  dropped; a single line Entry joins the dropped lines with spaces.
- **Does not accept drags that offer files** (`text/uri-list`), so dropping files on a form still
  reaches `Window.SetOnDropped`. Wrap the Entry in your own `DropTarget` to take file paths.
- While a drag hovers over an Entry without a selection, the caret shows where the text will
  go.
- **Its selection can be dragged out**: press inside the selection and drag. Pressing outside
  the selection still drag-selects. A click inside the selection, without dragging, clears it
  as before.
- The selection is offered for copy and move. On a move it is removed from the Entry when the
  drop completes.
- Dropping onto the same Entry moves or copies the text within it. Dropping inside the dragged
  text itself changes nothing.
- Password and disabled Entries never offer their text. On mobile a drag scrolls, so the
  selection is not offered there either.

### widget.Label

A `Selectable` Label offers its selection, as a copy only, when dragged from inside the
selection. As with Entry, this is not done on mobile.

---

## 8. Recipes

### Accept only some types, and show it

```go
type zone struct {
	widget.BaseWidget
	bg *canvas.Rectangle
}

func (z *zone) DragEntered(ev *fyne.DropEvent) bool {
	ok := slices.Contains(ev.Data.Types(), "application/x-myapp-card")
	if ok {
		z.bg.FillColor = theme.Color(theme.ColorNameSelection)
		z.bg.Refresh()
	}
	return ok
}

func (z *zone) DragMoved(*fyne.DropEvent) {}

func (z *zone) DragExited() { z.reset() }

func (z *zone) Dropped(ev *fyne.DropEvent) {
	z.reset()
	card := ev.Data.Data("application/x-myapp-card")
	// ...
}
```

`DragExited` is not called after `Dropped`, so reset the highlight in both.

### Reorder a list

Give each row a source with an app-specific type, and make the list area a hoverable
target that draws an insertion line:

```go
const rowType = "application/x-myapp-row"

// on the row template
func (r *row) DragStarted(*fyne.DragEvent) *fyne.DragContent {
	return &fyne.DragContent{
		Text:    r.label.Text, // so dragging to a text editor works too
		Custom:  map[string][]byte{rowType: []byte(strconv.Itoa(r.index))},
		Actions: fyne.DragMove,
	}
}

func (r *row) DragFinished(fyne.DragAction) {}

// on the list wrapper
func (l *reorderList) DragEntered(ev *fyne.DropEvent) bool {
	return slices.Contains(ev.Data.Types(), rowType)
}

func (l *reorderList) DragMoved(ev *fyne.DropEvent) {
	l.showMarkerAt(l.rowAt(ev.Position.Y)) // draw a line between rows
}

func (l *reorderList) DragExited() { l.hideMarker() }

func (l *reorderList) Dropped(ev *fyne.DropEvent) {
	l.hideMarker()
	from, _ := strconv.Atoi(string(ev.Data.Data(rowType)))
	l.move(from, l.rowAt(ev.Position.Y))
}
```

Because the row type is a plain MIME type, the same code moves rows between two windows, or
between two instances of the application.

### Drag a file out

```go
func (f *fileItem) DragStarted(*fyne.DragEvent) *fyne.DragContent {
	return &fyne.DragContent{URIs: []fyne.URI{f.uri}}
}
```

File managers copy the file; with `Actions: fyne.DragCopy | fyne.DragMove` the user can move it
with the modifier key. Then `DragFinished(fyne.DragMove)` means the file was moved away.

### Show a preview

```go
return &fyne.DragContent{Text: t, Preview: thumbnail} // an image.Image
```

The preview is drawn next to the pointer: by Fyne within its windows, and by the operating
system on Wayland and Windows. Large images are scaled down.

### Copy what you need

```go
func (t *target) Dropped(ev *fyne.DropEvent) {
	data := ev.Data.Data("image/png") // read now, it is not available later
	go process(data)
}
```

---

## 9. Testing your widgets

The `test` package drives the same session logic as the drivers, with the same event order:

```go
// MouseDown on the source, DragStarted, the lifecycle over the target, then
// MouseUp and DragFinished
test.DragAndDrop(canvas, from, to)
test.DragAndDropWithModifier(canvas, from, to, fyne.KeyModifierShift)

// another application dropping content, as a copy; returns the action
action := test.Drop(canvas, pos, (&fyne.DragContent{Text: "hi"}).AsData())

// another application dragging over and away again; returns whether it was accepted
accepted := test.DragOver(canvas, pos, data)
```

Positions are canvas positions. To simulate content from another application, create a
`DragContent` and pass `AsData()`.

---

## 10. Platform support

| | Between widgets and windows | Drop from other apps | Drag to other apps | Preview | Status |
|---|---|---|---|---|---|
| Linux, BSD: Wayland | yes | yes, with hover | yes | OS drag icon | tested |
| Linux, BSD: X11 | yes | yes, with hover | yes | within Fyne windows only | tested |
| Windows | yes | yes, with hover | yes | OS drag image | compiled, **not yet run** |
| macOS | yes | files only, at the drop | no | within Fyne windows only | no native integration yet |
| Android, iOS | within the window | no | no | no | in-process |
| Web | within the window | no | no | within the window | in-process |

"Tested" means run against other Fyne applications and Firefox, in both directions:
- Wayland in sway (wlroots 0.17), also against foot;
- X11 in Xephyr.

GNOME (mutter) and KDE (KWin) have not been tried yet. See section 11 for what is expected
there.

**Known limitations:**
- **Windows:** dragging out runs Windows' modal drag loop, and Fyne windows are not repainted until
  it ends. The drag image is unverified.
- **X11:** there is no preview image while the pointer is over another application's window.
- **macOS:** there is no native integration. Drops of files work through GLFW, and drags
  within the app work.
- **Mobile:** drags are in-process and have no preview.
- **While a drop waits on another application** (up to 2 s for data, or 5 s for an X11 target to
  confirm), the app does not react to clicks.
- **Windows custom formats:** data can carry trailing padding, because Windows reports the
  allocation size.

---

## 11. How it works

### Layers

```
fyne (dnd.go)              public API: DragSource, DropTarget, DragContent, DragData, ...
internal/dnd               shared logic: the Session (target lifecycle and action
                           negotiation), LazyData (on-demand native data), MIME mapping,
                           uri-list and Windows format codecs, own-drag detection
internal/driver/glfw       desktop: starts drags, routes them between windows, draws
  dnd.go                   the preview, and attaches native backends
  dnd_wayland.{go,c,h}     Wayland backend
  dnd_x11.{go,c,h}         X11 backend
  dnd_windows.{go,c,h}     Windows backend
internal/driver/mobile     in-process drags tied to one touch
test/dnd.go                test helpers using the same Session
```

### The in-process engine

`internal/driver/glfw/dnd.go` owns at most one outgoing drag per process (`gLDriver.drag`).

- In **in-process mode**, Fyne follows the pointer through GLFW and finds the window under it,
  by window position where the platform reports one. That window runs a `dnd.Session` against
  its canvas.
- In **native mode**, the operating system owns the pointer, and the backend reports the end of
  the drag.

Either way, `finishDrag` calls `DragFinished`, sends `MouseUp` to the object that got
`MouseDown`, and resets the pointer state.

Drags arriving over a window, from the engine or from a backend, use
`window.dndEnter/dndUpdate/dndLeave/dndDrop`. These also implement the `SetOnDropped`
fallback.

### Own drags

Native drags started by Fyne offer a private type named
`application/x-fyne-drag-session-<token>`, with a random token per process. A window that
receives a drag offering its own process's type uses the in-memory content.

The type *name* identifies the drag, so no data is read. Reading data from ourselves would
deadlock on Wayland, where it is delivered through the main loop.

### Backends

A backend implements `dndBackend`:

- `attach` and `detach` per window;
- `startDrag`: take a drag to the OS, or decline and let it run in-process;
- `cancelDrag`;
- `shutdown`.

Backends that keep drags in-process, but deliver them to other applications' windows, also
implement `dragRouter` (X11).

#### Wayland

- **Drop target:** our own `wl_data_device` (version 3) on GLFW's default event queue. Its
  events run on the main thread while GLFW polls, so `accept` and `set_actions` are answered
  immediately, and again on every motion. The data is read with `wl_data_offer.receive` during
  the drop, with a timeout.
- **Drag source:** `start_drag` needs the serial of the button press. GLFW keeps it private, so
  the backend has its own `wl_pointer`. The `wl_data_source` lives on a private event queue
  with its own thread, so `send` requests are answered even while the main thread is blocked.
  The preview becomes the drag icon surface (`wl_shm`).
- **GLFW's own data device:** GLFW creates its own version 1 data device, for the clipboard and
  file drops, and it breaks drags:
  - mutter only sends events to the newest data device of a client;
  - wlroots sends drags to all of them, and treats GLFW destroying its offer on entering a
    drag without files as the end of the drop.

  So the backend switches GLFW to *our* data device, by replacing the pointer in GLFW's state
  (found next to the `wl_display` pointer, each candidate probed before it is read). GLFW keeps
  receiving the clipboard events through its listeners. Its own device is kept alive with a
  listener that does nothing, because destroying it would make libwayland lose track of
  object ids.

  If GLFW's state cannot be found (for example after a GLFW update), a warning is logged and
  drags may end early. The clean fix is a GLFW option to take over its data device.
- **Pointer position:** GLFW does not report the pointer position when the pointer enters a
  surface. The backend reports it from its own pointer, so a click right after a drop lands
  in the right place.

#### X11

- **Private connection:** the backend uses its own X connection with an event thread.
- **Drop target:** every Fyne window gets an unmapped proxy window, set as `XdndProxy` on the
  GLFW window, so XDND messages reach our connection instead of GLFW's (which only handles
  files).
  - Positions are answered with `XdndStatus` from the main thread.
  - Data is converted with `XConvertSelection` at the drop, including INCR transfers.
  - The drop is confirmed with `XdndFinished`.
  - The source's requested action is preferred, and copy is always allowed.
- **Drag source:** GLFW keeps reporting the pointer while the button is held, so drags stay
  in-process.
  - For each position, the backend looks for the XDND aware window under the pointer.
  - If it is one of ours, the drag stays in-process.
  - If it belongs to another application, our connection becomes the XDND source: it owns
    `XdndSelection`, sends one position per status, and answers `TARGETS` and the data from
    the thread.

#### Windows

The backend uses OLE, written against the COM types of the Windows headers.
- **Drop target:** every window registers an `IDropTarget`, which replaces GLFW's
  `WM_DROPFILES`. The offered formats are listed with `EnumFormatEtc` and read with `GetData`
  at the drop.
- **Drag source:** `DoDragDrop` runs once the current batch of events has been processed.
  It is a modal loop and must not start inside a GLFW callback.
  - The data object keeps formats set by others, such as the shell's drag image.
  - The preview is given to `IDragSourceHelper`.
- `OleInitialize` runs on the main thread when the first window is attached. If it fails, the
  window keeps GLFW's file drops.

### Threading

Every Fyne callback runs on the main goroutine:
- Windows and Wayland drop events already run on the main thread.
- X11 events and the Wayland source thread hand work to the main loop with
  `runOnMainWithWait(f, false)`. They never wait for it, because the main thread joins those
  threads when cleaning up.

---

## 12. Testing the native integrations

Unit tests cover the shared logic, the format codecs and the driver integration. `TestMain`
in the GLFW driver disables native backends, so window tests behave the same on any machine.

The native backends are tested end to end with a harness, kept in the demo repository
([uidbz/fyne-dnd-demo](https://github.com/uidbz/fyne-dnd-demo), `harness/`):
- a headless sway compositor for Wayland, or Xephyr inside it for X11, so nothing appears on
  the desktop;
- a small client that drives a virtual pointer (`zwlr_virtual_pointer_v1`);
- a probe application that logs every drag and drop event;
- scripts that run the scenarios: text, files, custom data, moves, rejection, `SetOnDropped`,
  previews, drops onto the source's own window, and repeated drags. Separate scripts check
  interoperability with Firefox, and with foot on Wayland.

---

## 13. Troubleshooting

**DragEntered is never called.**
- Check that the object is the topmost one under the pointer. Overlays and popups block what
  is under them.
- For drags from other applications, check the log for "Native drag and drop is not
  available". In that case only files arrive, at the drop.

**Data() returns nil.**
- Call it inside `Dropped`, not in `DragEntered`.
- Check that the type is in `Types()`.

**My Draggable stopped receiving drags.**
A `DragSource` is asked first when the press is on it, unless a `Draggable` inside it is under
the press. Return nil from `DragStarted` when the gesture is not a drag and drop.

**Wayland: "Could not share the Wayland data device with GLFW".**
The GLFW state layout was not recognised (see section 11). Drags may end early, and the
clipboard may stop updating. Please report the GLFW version.

**Disabling native integration.**
Build with `-tags no_native_dnd`. Drags then stay within the application, and file drops come
from GLFW.
