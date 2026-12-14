package fyne

import (
	"image"
	"slices"
	"strings"
)

// MIME types used by the drag and drop API. Custom formats may use any other
// MIME type string, for example "image/png" or "application/x-myapp-row".
const (
	// MimeTypeText is the MIME type of plain, UTF-8 encoded, text drag data.
	//
	// Since: 2.9
	MimeTypeText = "text/plain"

	// MimeTypeURIList is the MIME type of a list of URIs, usually files (see RFC 2483).
	//
	// Since: 2.9
	MimeTypeURIList = "text/uri-list"

	// MimeTypeImagePNG is the MIME type of PNG image drag data.
	//
	// Since: 2.9
	MimeTypeImagePNG = "image/png"
)

// DragData gives access to the content offered by a drag and drop operation.
//
// Types is always available. The content accessors are only guaranteed to return
// data while handling [DropTarget.Dropped], as the operating system provides the
// content lazily and only for the duration of the drop.
//
// Since: 2.9
type DragData interface {
	// Types returns the MIME types offered, for example "text/plain" or "text/uri-list".
	Types() []string
	// Text returns the plain text content, or "" if no text is offered.
	Text() string
	// URIs returns the URIs (usually files) offered, or nil if none.
	URIs() []URI
	// Data returns the raw bytes of the given MIME type, or nil if it is not available.
	// Text is returned UTF-8 encoded and a URI list in the "text/uri-list" format.
	Data(mimeType string) []byte
}

// DragContent describes the content a [DragSource] offers.
// Use [DragContent.AsData] to view it through the [DragData] interface.
//
// Since: 2.9
type DragContent struct {
	// Text is offered as "text/plain" (UTF-8) when not empty.
	Text string
	// URIs are offered as "text/uri-list" (files on the desktop) when not empty.
	URIs []URI
	// Custom holds any additional formats keyed by MIME type,
	// for example "image/png" or "application/x-myapp-row".
	// Use the Text and URIs fields for "text/plain" and "text/uri-list",
	// Custom entries for those two types are ignored.
	Custom map[string][]byte
	// Actions lists the operations the source allows, combined as a bit mask.
	// The zero value means [DragCopy].
	Actions DragAction
	// Preview is an optional image shown next to the pointer while dragging.
	Preview image.Image
}

// AsData returns a [DragData] view of this content. Types reports "text/plain"
// if Text is set, "text/uri-list" if URIs is set, then the Custom types in
// sorted order.
//
// Since: 2.9
func (c *DragContent) AsData() DragData {
	if c == nil {
		return &contentData{content: &DragContent{}}
	}
	return &contentData{content: c}
}

// contentData is the DragData adapter returned by DragContent.AsData.
type contentData struct {
	content *DragContent
}

func (d *contentData) Types() []string {
	types := make([]string, 0, 2+len(d.content.Custom))
	if d.content.Text != "" {
		types = append(types, MimeTypeText)
	}
	if len(d.content.URIs) > 0 {
		types = append(types, MimeTypeURIList)
	}

	custom := make([]string, 0, len(d.content.Custom))
	for mime := range d.content.Custom {
		if mime == MimeTypeText || mime == MimeTypeURIList {
			continue // only the Text and URIs fields provide these
		}
		custom = append(custom, mime)
	}
	slices.Sort(custom)
	return append(types, custom...)
}

func (d *contentData) Text() string {
	return d.content.Text
}

func (d *contentData) URIs() []URI {
	if len(d.content.URIs) == 0 {
		return nil
	}
	return d.content.URIs
}

func (d *contentData) Data(mimeType string) []byte {
	switch mimeType {
	case MimeTypeText:
		if d.content.Text == "" {
			return nil
		}
		return []byte(d.content.Text)
	case MimeTypeURIList:
		if len(d.content.URIs) == 0 {
			return nil
		}
		return encodeURIList(d.content.URIs)
	}
	return d.content.Custom[mimeType]
}

// encodeURIList encodes the given URIs as an RFC 2483 "text/uri-list" payload.
func encodeURIList(uris []URI) []byte {
	var b strings.Builder
	for _, u := range uris {
		if u == nil {
			continue
		}
		b.WriteString(u.String())
		b.WriteString("\r\n")
	}
	return []byte(b.String())
}

// DragAction describes what happens to dragged content when it is dropped.
// Values are combined as a bit mask when a source lists the actions it allows.
//
// Since: 2.9
type DragAction int

const (
	// DragNone means nothing happened: the drag was cancelled or rejected.
	//
	// Since: 2.9
	DragNone DragAction = 0

	// DragCopy means the target receives a copy of the content (the default).
	//
	// Since: 2.9
	DragCopy DragAction = 1

	// DragMove means the source should delete the content once the drop has finished.
	//
	// Since: 2.9
	DragMove DragAction = 2

	// DragLink means the target references the content (a shortcut or link).
	//
	// Since: 2.9
	DragLink DragAction = 4
)

// DropEvent describes a drag moving over, or being dropped onto, a [DropTarget].
//
// Since: 2.9
type DropEvent struct {
	PointEvent
	// Data gives access to the content being dragged.
	Data DragData
	// Action is the negotiated action for this drop. It depends on the actions
	// the source allows and can change with modifier keys while dragging.
	Action DragAction
}

// DragSource is implemented by [CanvasObject]s that can start a drag and drop
// operation carrying content to other objects, windows or applications.
//
// Since: 2.9
type DragSource interface {
	// DragStarted is called once, when a drag gesture begins on this object.
	// Return the content to drag, or nil to not start a drag and drop
	// ([Draggable] handling, if implemented, then continues as normal).
	DragStarted(*DragEvent) *DragContent
	// DragFinished is called once the operation ends with the action the target
	// performed. [DragNone] means the drag was cancelled or rejected.
	// On [DragMove] the source should remove the content.
	DragFinished(DragAction)
}

// DropTarget is implemented by [CanvasObject]s that can receive dropped content,
// from this app or from other applications.
//
// The topmost DropTarget under the pointer is asked whether it accepts a drag.
// If it declines, it is not asked again until the pointer has left it.
//
// Since: 2.9
type DropTarget interface {
	// DragEntered is called when a drag enters this object. Inspect ev.Data.Types()
	// and return true to accept the drop.
	DragEntered(ev *DropEvent) bool
	// Dropped is called when accepted content is dropped onto this object.
	// The content of ev.Data is only available during this call.
	Dropped(ev *DropEvent)
}

// DropHoverable is an optional extension of [DropTarget] for objects that want to
// update their rendering (for example an insertion marker) while an accepted drag
// is over them.
//
// Since: 2.9
type DropHoverable interface {
	DropTarget
	// DragMoved is called as the pointer moves within an accepted target.
	DragMoved(ev *DropEvent)
	// DragExited is called when an accepted drag moves away from this object
	// (it is not called when the content was dropped here).
	DragExited()
}
