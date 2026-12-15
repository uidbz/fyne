package dnd

import (
	"encoding/binary"
	"strings"
	"unicode/utf16"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
)

// The formats used by the Windows clipboard and drag and drop are encoded
// here, so that they can be tested on any platform.

// dropFilesHeader is the size of the DROPFILES structure: pFiles, pt.x, pt.y,
// fNC and fWide, each 4 bytes.
const dropFilesHeader = 20

// DecodeUTF16 converts NUL terminated little endian UTF-16 to UTF-8.
func DecodeUTF16(b []byte) []byte {
	units := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u := binary.LittleEndian.Uint16(b[i:])
		if u == 0 {
			break
		}
		units = append(units, u)
	}
	return []byte(string(utf16.Decode(units)))
}

// EncodeUTF16 converts UTF-8 to NUL terminated little endian UTF-16.
func EncodeUTF16(s string) []byte {
	units := utf16.Encode([]rune(s))
	out := make([]byte, (len(units)+1)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(out[i*2:], u)
	}
	return out
}

// DecodeANSI converts NUL terminated 8 bit text, treated as Latin-1, to UTF-8.
func DecodeANSI(b []byte) []byte {
	for i, c := range b {
		if c == 0 {
			b = b[:i]
			break
		}
	}
	return latin1ToUTF8(b)
}

// ParseDropFiles decodes a DROPFILES structure (CF_HDROP) into file paths.
func ParseDropFiles(b []byte) []string {
	if len(b) < dropFilesHeader {
		return nil
	}
	offset := int(binary.LittleEndian.Uint32(b[0:]))
	wide := binary.LittleEndian.Uint32(b[16:]) != 0
	if offset < dropFilesHeader || offset > len(b) {
		return nil
	}

	var paths []string
	data := b[offset:]
	if wide {
		var units []uint16
		for i := 0; i+1 < len(data); i += 2 {
			u := binary.LittleEndian.Uint16(data[i:])
			if u != 0 {
				units = append(units, u)
				continue
			}
			if len(units) == 0 {
				break // the double NUL that ends the list
			}
			paths = append(paths, string(utf16.Decode(units)))
			units = nil
		}
		return paths
	}

	start := 0
	for i, c := range data {
		if c != 0 {
			continue
		}
		if i == start {
			break
		}
		paths = append(paths, string(latin1ToUTF8(data[start:i])))
		start = i + 1
	}
	return paths
}

// EncodeDropFiles encodes file paths as a wide DROPFILES structure (CF_HDROP).
func EncodeDropFiles(paths []string) []byte {
	out := make([]byte, dropFilesHeader)
	binary.LittleEndian.PutUint32(out[0:], dropFilesHeader)
	binary.LittleEndian.PutUint32(out[16:], 1) // fWide
	for _, p := range paths {
		out = append(out, EncodeUTF16(p)...)
	}
	return append(out, 0, 0)
}

// DropFilesToURIList converts CF_HDROP data into a "text/uri-list".
func DropFilesToURIList(b []byte) []byte {
	paths := ParseDropFiles(b)
	uris := make([]fyne.URI, 0, len(paths))
	for _, p := range paths {
		uris = append(uris, storage.NewFileURI(p))
	}
	if len(uris) == 0 {
		return nil
	}
	return EncodeURIList(uris)
}

// URLToURIList converts UniformResourceLocatorW data into a "text/uri-list".
func URLToURIList(b []byte) []byte {
	url := DecodeUTF16(b)
	if len(url) == 0 {
		return nil
	}
	return append(url, '\r', '\n')
}

// WindowsOffers maps the formats offered by a Windows drag source to the
// MIME types presented to Fyne, best format first for each type. Formats
// with standard names are converted; registered formats named like a MIME
// type are passed through.
func WindowsOffers(formats []string) []Offer {
	var offers []Offer
	add := func(name, mime string, decode func([]byte) []byte) {
		for _, f := range formats {
			if f == name {
				offers = append(offers, Offer{MIME: mime, Native: name, Decode: decode})
				return
			}
		}
	}
	add("CF_UNICODETEXT", fyne.MimeTypeText, DecodeUTF16)
	add("CF_TEXT", fyne.MimeTypeText, DecodeANSI)
	add("CF_HDROP", fyne.MimeTypeURIList, DropFilesToURIList)
	add("UniformResourceLocatorW", fyne.MimeTypeURIList, URLToURIList)
	add("PNG", fyne.MimeTypeImagePNG, nil)
	for _, f := range formats {
		if len(f) > 2 && containsSlash(f) {
			offers = append(offers, Offer{MIME: f, Native: f})
		}
	}
	return offers
}

func containsSlash(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '/' {
			return true
		}
	}
	return false
}

// Format is the content of a drag in one native format.
type Format struct {
	Name string
	Data []byte
}

// WindowsFormats lists the content offered by a drag, of the given types, as
// clipboard formats: text as CF_UNICODETEXT, files as CF_HDROP, other URIs
// as UniformResourceLocatorW, PNG images as "PNG" and every other type as a
// format registered with its MIME type name.
func WindowsFormats(data fyne.DragData, types []string) []Format {
	var formats []Format
	for _, t := range types {
		switch {
		case t == fyne.MimeTypeText:
			formats = append(formats, Format{"CF_UNICODETEXT", EncodeUTF16(data.Text())})
			if ascii, ok := encodeASCII(data.Text()); ok {
				formats = append(formats, Format{"CF_TEXT", ascii}) // for targets that only take ANSI text
			}
		case t == fyne.MimeTypeURIList:
			var paths []string
			var url fyne.URI
			for _, u := range data.URIs() {
				if u.Scheme() == fyne.URISchemeFile {
					paths = append(paths, windowsPath(u.Path()))
				} else if url == nil {
					url = u
				}
			}
			if len(paths) > 0 {
				formats = append(formats, Format{"CF_HDROP", EncodeDropFiles(paths)})
			}
			if url != nil {
				formats = append(formats, Format{"UniformResourceLocatorW", EncodeUTF16(url.String())})
			}
			formats = append(formats, Format{fyne.MimeTypeURIList, data.Data(t)})
		case t == fyne.MimeTypeImagePNG:
			formats = append(formats, Format{"PNG", data.Data(t)})
		case IsSessionType(t):
			formats = append(formats, Format{t, []byte{1}})
		default:
			formats = append(formats, Format{t, data.Data(t)})
		}
	}
	return formats
}

// windowsPath turns the path of a file URI into a Windows path:
// "/C:/x/y" and "C:/x/y" become "C:\\x\\y".
func windowsPath(p string) string {
	if len(p) >= 3 && p[0] == '/' && isDrive(p[1:3]) {
		p = p[1:]
	}
	return strings.ReplaceAll(p, "/", "\\")
}

// encodeASCII encodes 7 bit text as NUL terminated CF_TEXT, if it can.
func encodeASCII(s string) ([]byte, bool) {
	out := make([]byte, 0, len(s)+1)
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return nil, false
		}
		out = append(out, s[i])
	}
	return append(out, 0), true
}
