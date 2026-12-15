//go:build (linux || freebsd || openbsd || netbsd) && !wasm && !test_web_driver && !no_native_dnd && (x11 || !wayland)

package glfw

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/internal/dnd"
	"github.com/stretchr/testify/assert"
)

func TestX11_Formats(t *testing.T) {
	content := &fyne.DragContent{Text: "café", Custom: map[string][]byte{"application/x-a": {1}}}
	drag := &dragOut{content: content, data: content.AsData()}

	got := map[string][]byte{}
	var order []string
	for _, f := range x11Formats(drag) {
		got[f.mime] = f.data
		order = append(order, f.mime)
	}
	assert.Equal(t, []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "TEXT", "STRING",
		"application/x-a", dnd.SessionType()}, order)
	assert.Equal(t, []byte("café"), got["UTF8_STRING"])
	assert.Equal(t, []byte{'c', 'a', 'f', 0xe9}, got["STRING"], "STRING is Latin-1")
}

func TestX11_Latin1(t *testing.T) {
	latin, ok := toLatin1([]byte("naïve"))
	assert.True(t, ok)
	assert.Equal(t, []byte{'n', 'a', 0xef, 'v', 'e'}, latin)

	_, ok = toLatin1([]byte("日本"))
	assert.False(t, ok, "no STRING target for text outside Latin-1")
}
