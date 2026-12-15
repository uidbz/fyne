package dnd

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	"github.com/stretchr/testify/assert"
)

func TestUTF16(t *testing.T) {
	b := EncodeUTF16("héllo 😀")
	assert.Equal(t, []byte{0, 0}, b[len(b)-2:], "NUL terminated")
	assert.Equal(t, "héllo 😀", string(DecodeUTF16(b)))
	assert.Equal(t, "ab", string(DecodeUTF16([]byte{'a', 0, 'b', 0, 0, 0, 'x', 0})), "stops at NUL")
	assert.Equal(t, "café", string(DecodeANSI([]byte{'c', 'a', 'f', 0xe9, 0, 'x'})))
}

func TestDropFiles(t *testing.T) {
	paths := []string{`C:\Users\ü\a.txt`, `D:\b c.png`}
	b := EncodeDropFiles(paths)
	assert.Equal(t, uint8(20), b[0], "pFiles")
	assert.Equal(t, uint8(1), b[16], "fWide")
	assert.Equal(t, []byte{0, 0, 0, 0}, b[len(b)-4:], "the last path and the list end with NUL")
	assert.Equal(t, paths, ParseDropFiles(b))

	ansi := append(make([]byte, 20), []byte("a.txt\x00b.txt\x00\x00")...)
	ansi[0] = 20
	assert.Equal(t, []string{"a.txt", "b.txt"}, ParseDropFiles(ansi))

	assert.Nil(t, ParseDropFiles([]byte{1, 2}))
	bad := make([]byte, 20)
	bad[0] = 200 // offset beyond the data
	assert.Nil(t, ParseDropFiles(bad))
}

func TestWindowsOffers(t *testing.T) {
	offers := WindowsOffers([]string{"CF_TEXT", "Shell IDList Array", "CF_HDROP", "CF_UNICODETEXT",
		"application/x-a", "PNG", "FileGroupDescriptorW"})
	var got []string
	for _, o := range offers {
		got = append(got, o.MIME+"="+o.Native)
	}
	assert.Equal(t, []string{"text/plain=CF_UNICODETEXT", "text/plain=CF_TEXT", "text/uri-list=CF_HDROP",
		"image/png=PNG", "application/x-a=application/x-a"}, got)

	files := EncodeDropFiles([]string{"/tmp/a.txt"})
	d := NewLazyData(WindowsOffers([]string{"CF_HDROP"}), func(string) []byte { return files })
	assert.Equal(t, []fyne.URI{storage.NewFileURI("/tmp/a.txt")}, d.URIs())

	url := NewLazyData(WindowsOffers([]string{"UniformResourceLocatorW"}), func(string) []byte {
		return EncodeUTF16("https://fyne.io/")
	})
	assert.Equal(t, "https://fyne.io/", url.URIs()[0].String())
}

func TestWindowsFormats(t *testing.T) {
	web, _ := storage.ParseURI("https://fyne.io")
	content := &fyne.DragContent{
		Text:   "hi",
		URIs:   []fyne.URI{storage.NewFileURI("/tmp/a.txt"), web},
		Custom: map[string][]byte{"image/png": {1}, "application/x-a": {2}},
	}
	data := content.AsData()
	formats := WindowsFormats(data, append(data.Types(), SessionType()))

	var names []string
	byName := map[string][]byte{}
	for _, f := range formats {
		names = append(names, f.Name)
		byName[f.Name] = f.Data
	}
	assert.Equal(t, []string{"CF_UNICODETEXT", "CF_TEXT", "CF_HDROP", "UniformResourceLocatorW", "text/uri-list",
		"application/x-a", "PNG", SessionType()}, names)
	assert.Equal(t, "hi", string(DecodeUTF16(byName["CF_UNICODETEXT"])))
	assert.Equal(t, []string{windowsPath(storage.NewFileURI("/tmp/a.txt").Path())}, ParseDropFiles(byName["CF_HDROP"]))
	assert.NotContains(t, ParseDropFiles(byName["CF_HDROP"])[0], "/", "Windows separators")
	assert.Equal(t, []byte("hi\x00"), byName["CF_TEXT"])
	assert.Equal(t, "https://fyne.io", string(DecodeUTF16(byName["UniformResourceLocatorW"])))
	assert.Equal(t, []byte{1}, byName["PNG"])

	// the formats read back as the same content
	back := NewLazyData(WindowsOffers(names), func(name string) []byte { return byName[name] })
	assert.Equal(t, "hi", back.Text())
}

func TestWindowsPath(t *testing.T) {
	assert.Equal(t, `C:\Users\a b.txt`, windowsPath("/C:/Users/a b.txt"))
	assert.Equal(t, `C:\Users\a.txt`, windowsPath("C:/Users/a.txt"))
	assert.Equal(t, `\\server\share\a`, windowsPath("//server/share/a"))
	_, ok := encodeASCII("café")
	assert.False(t, ok)
}
