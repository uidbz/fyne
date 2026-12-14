package dnd

import (
	"strings"

	"fyne.io/fyne/v2"
)

// Offer describes one format offered by a native drag source, and how it is
// presented to Fyne.
type Offer struct {
	// MIME is the type reported through fyne.DragData, for example fyne.MimeTypeText.
	MIME string
	// Native is the platform name used to request the content from the source.
	Native string
	// Decode, if set, converts the native bytes into the format documented for MIME
	// (for example Latin-1 or UTF-16 text into UTF-8).
	Decode func([]byte) []byte
}

// LazyData is a fyne.DragData backed by a native drag source. Content is
// requested from the source on first use and cached. Once Invalidate has been
// called (after the drop) only the types remain available.
//
// It must only be used on the Fyne main goroutine.
type LazyData struct {
	offers []Offer
	types  []string
	fetch  func(native string) []byte
	cache  map[string][]byte
	valid  bool
}

// NewLazyData returns the content of a native drag offering the given formats,
// in order of preference for each MIME type. The fetch function is called on
// the main goroutine and must bound the time it waits for the source.
func NewLazyData(offers []Offer, fetch func(native string) []byte) *LazyData {
	d := &LazyData{fetch: fetch, cache: map[string][]byte{}, valid: true}
	for _, o := range offers {
		if o.MIME == "" || IsSessionType(o.MIME) {
			continue
		}
		d.offers = append(d.offers, o)
		if !contains(d.types, o.MIME) {
			d.types = append(d.types, o.MIME)
		}
	}
	return d
}

// Types returns the offered MIME types.
func (d *LazyData) Types() []string {
	return d.types
}

// Text returns the plain text content, or "" if none is offered.
func (d *LazyData) Text() string {
	return string(d.Data(fyne.MimeTypeText))
}

// URIs returns the offered URIs, or nil if none.
func (d *LazyData) URIs() []fyne.URI {
	uris := ParseURIList(d.Data(fyne.MimeTypeURIList))
	if len(uris) == 0 {
		return nil
	}
	return uris
}

// Data returns the content for the given MIME type, requesting it from the
// source if it has not been fetched yet.
func (d *LazyData) Data(mime string) []byte {
	if cached, ok := d.cache[mime]; ok {
		return cached
	}
	if !d.valid || d.fetch == nil {
		return nil
	}

	var data []byte
	for _, o := range d.offers {
		if o.MIME != mime {
			continue
		}
		data = d.fetch(o.Native)
		if data == nil {
			continue // try the next native format for this type
		}
		if o.Decode != nil {
			data = o.Decode(data)
		}
		break
	}
	d.cache[mime] = data
	return data
}

// Invalidate ends access to the native source. Data already requested stays
// available, as the drop target may have stored the DragData.
func (d *LazyData) Invalidate() {
	d.valid = false
}

// NormalizeTypes maps the format names offered by a Unix style source (X11
// atom names, Wayland and macOS MIME types) to the MIME types presented to
// Fyne, ordered so that the best native format for each type comes first.
// Unknown names that look like MIME types are passed through unchanged.
func NormalizeTypes(native []string) []Offer {
	var text, rest []Offer
	for _, name := range native {
		if rank := textRank(name); rank >= 0 {
			text = append(text, Offer{MIME: fyne.MimeTypeText, Native: name, Decode: textDecoder(name)})
			continue
		}

		switch {
		case name == fyne.MimeTypeURIList:
			rest = append(rest, Offer{MIME: fyne.MimeTypeURIList, Native: name})
		case IsSessionType(name):
			rest = append(rest, Offer{MIME: name, Native: name})
		case strings.Contains(name, "/") && !strings.HasPrefix(name, "text/plain"):
			rest = append(rest, Offer{MIME: name, Native: name})
		}
	}

	// sort text formats by preference (stable insertion sort, few items)
	for i := 1; i < len(text); i++ {
		for j := i; j > 0 && textRank(text[j].Native) < textRank(text[j-1].Native); j-- {
			text[j], text[j-1] = text[j-1], text[j]
		}
	}
	return append(text, rest...)
}

// textRank returns the preference of a native text format, lower is better,
// or -1 if the name is not a plain text format.
func textRank(name string) int {
	switch strings.ToLower(strings.ReplaceAll(name, " ", "")) {
	case "text/plain;charset=utf-8":
		return 0
	case "utf8_string":
		return 1
	case "text/plain":
		return 2
	case "string":
		return 3
	case "text":
		return 4
	}
	return -1
}

func textDecoder(name string) func([]byte) []byte {
	if strings.EqualFold(name, "STRING") {
		return latin1ToUTF8
	}
	return nil
}

// latin1ToUTF8 converts ISO 8859-1 text, used by the X11 STRING target.
func latin1ToUTF8(b []byte) []byte {
	out := make([]rune, len(b))
	for i, c := range b {
		out[i] = rune(c)
	}
	return []byte(string(out))
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}
