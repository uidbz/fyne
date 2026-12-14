package dnd

import (
	"runtime"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	"github.com/stretchr/testify/assert"
)

func mustParse(t *testing.T, s string) fyne.URI {
	t.Helper()
	u, err := storage.ParseURI(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestParseURIList(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		want []fyne.URI
	}{
		"crlf": {
			in:   "file:///tmp/a.txt\r\nfile:///tmp/b.txt\r\n",
			want: []fyne.URI{storage.NewFileURI("/tmp/a.txt"), storage.NewFileURI("/tmp/b.txt")},
		},
		"lf and cr only": {
			in:   "file:///tmp/a.txt\nfile:///tmp/b.txt\rfile:///tmp/c.txt",
			want: []fyne.URI{storage.NewFileURI("/tmp/a.txt"), storage.NewFileURI("/tmp/b.txt"), storage.NewFileURI("/tmp/c.txt")},
		},
		"comments and blank lines": {
			in:   "# a comment\r\n\r\nfile:///tmp/a.txt\r\n#another\r\n",
			want: []fyne.URI{storage.NewFileURI("/tmp/a.txt")},
		},
		"surrounding whitespace is not part of the uri": {
			in:   "  file:///tmp/a.txt \r\n\tfile:///tmp/b.txt\r\n",
			want: []fyne.URI{storage.NewFileURI("/tmp/a.txt"), storage.NewFileURI("/tmp/b.txt")},
		},
		"percent encoding": {
			in:   "file:///tmp/with%20space%23and%25.txt\r\n",
			want: []fyne.URI{storage.NewFileURI("/tmp/with space#and%.txt")},
		},
		"localhost": {
			in:   "file://localhost/tmp/a.txt\r\n",
			want: []fyne.URI{storage.NewFileURI("/tmp/a.txt")},
		},
		"trailing nul from some sources": {
			in:   "file:///tmp/a.txt\r\n\x00",
			want: []fyne.URI{storage.NewFileURI("/tmp/a.txt")},
		},
		"other schemes": {
			in:   "https://fyne.io/docs\r\n",
			want: []fyne.URI{mustParse(t, "https://fyne.io/docs")},
		},
		"malformed and schemeless entries are skipped": {
			in:   "not a uri\r\n%zz\r\nfile:///tmp/a.txt\r\n",
			want: []fyne.URI{storage.NewFileURI("/tmp/a.txt")},
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, ParseURIList([]byte(tc.in)))
		})
	}
}

func TestParseURIList_Drives(t *testing.T) {
	got := ParseURIList([]byte("file:///C:/Users/a.txt\r\nfile://C:/Users/b.txt\r\n"))
	if runtime.GOOS == "windows" {
		assert.Equal(t, []fyne.URI{storage.NewFileURI("C:/Users/a.txt"), storage.NewFileURI("C:/Users/b.txt")}, got)
		return
	}

	// elsewhere "/C:/Users/a.txt" is an ordinary absolute path
	assert.Equal(t, storage.NewFileURI("/C:/Users/a.txt"), got[0])
}

func TestParseURIList_Empty(t *testing.T) {
	assert.Nil(t, ParseURIList(nil))
	assert.Empty(t, ParseURIList([]byte("\r\n# only a comment\r\n")))
}

func TestEncodeURIList(t *testing.T) {
	uris := []fyne.URI{storage.NewFileURI("/tmp/a b.txt"), nil, mustParse(t, "https://fyne.io")}
	assert.Equal(t, "file:///tmp/a%20b.txt\r\nhttps://fyne.io\r\n", string(EncodeURIList(uris)))
}

func TestURIListRoundTrip(t *testing.T) {
	uris := []fyne.URI{storage.NewFileURI("/tmp/a b#c%d.txt"), storage.NewFileURI("/tmp/ü.txt")}
	assert.Equal(t, uris, ParseURIList(EncodeURIList(uris)))
}
