package dnd

import (
	"fmt"
	"net/url"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/internal/goos"
	"fyne.io/fyne/v2/storage"
)

// ParseURIList decodes an RFC 2483 "text/uri-list" payload into URIs.
// Lines are separated by CRLF (LF or CR alone are accepted too), surrounding
// whitespace is ignored and lines starting with '#' are comments. File URIs
// are decoded to local paths: the host "localhost" is ignored and, on Windows,
// a drive letter path ("file:///C:/x", or Fyne's "file://C:/x") becomes "C:/x".
// Entries that cannot be parsed are skipped.
func ParseURIList(b []byte) []fyne.URI {
	if len(b) == 0 {
		return nil
	}

	lines := strings.FieldsFunc(string(b), func(r rune) bool {
		return r == '\r' || r == '\n' || r == 0
	})
	uris := make([]fyne.URI, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}

		uri, err := uriFromLine(line)
		if err != nil {
			continue // ignore malformed entries
		}
		uris = append(uris, uri)
	}
	return uris
}

// EncodeURIList encodes the given URIs as an RFC 2483 "text/uri-list" payload.
func EncodeURIList(uris []fyne.URI) []byte {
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

func uriFromLine(line string) (fyne.URI, error) {
	u, err := url.Parse(line)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "" {
		return nil, fmt.Errorf("missing scheme in URI %q", line)
	}
	if !strings.EqualFold(u.Scheme, fyne.URISchemeFile) {
		return storage.ParseURI(line)
	}

	if u.Opaque != "" {
		return nil, fmt.Errorf("invalid opaque file URI %q", line)
	}
	path := u.Path // already percent-decoded by net/url
	windows := runtime.GOOS == goos.Windows
	switch {
	case windows && isDrive(u.Host):
		path = u.Host + path // Fyne's Windows form, "file://C:/x"
	case windows && len(path) >= 3 && path[0] == '/' && isDrive(path[1:3]):
		path = path[1:] // RFC 8089, "file:///C:/x" refers to "C:/x"
	case u.Host != "" && !strings.EqualFold(u.Host, "localhost"):
		path = "//" + u.Host + path // a network share
	}
	if path == "" {
		return nil, fmt.Errorf("empty path in file URI %q", line)
	}
	return storage.NewFileURI(path), nil
}

func isDrive(s string) bool {
	return len(s) == 2 && s[1] == ':' && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z'))
}
