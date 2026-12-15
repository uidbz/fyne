package dnd

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	"github.com/stretchr/testify/assert"
)

func TestLazyData(t *testing.T) {
	fetched := map[string]int{}
	d := NewLazyData(NormalizeTypes([]string{"UTF8_STRING", "text/uri-list", "application/x-custom"}), func(native string) []byte {
		fetched[native]++
		switch native {
		case "UTF8_STRING":
			return []byte("héllo")
		case "text/uri-list":
			return []byte("file:///tmp/a.txt\r\n")
		case "application/x-custom":
			return []byte{1, 2, 3}
		}
		return nil
	})

	assert.Equal(t, []string{fyne.MimeTypeText, fyne.MimeTypeURIList, "application/x-custom"}, d.Types())
	assert.Equal(t, "héllo", d.Text())
	assert.Equal(t, "héllo", d.Text())
	assert.Equal(t, 1, fetched["UTF8_STRING"], "content is cached")
	assert.Equal(t, []fyne.URI{storage.NewFileURI("/tmp/a.txt")}, d.URIs())
	assert.Equal(t, []byte{1, 2, 3}, d.Data("application/x-custom"))
	assert.Nil(t, d.Data("image/png"))
}

func TestLazyData_Invalidate(t *testing.T) {
	d := NewLazyData(NormalizeTypes([]string{"text/plain", "image/png"}), func(native string) []byte {
		return []byte(native)
	})
	assert.Equal(t, "text/plain", d.Text())

	d.Invalidate()
	assert.Equal(t, "text/plain", d.Text(), "already fetched content stays available")
	assert.Nil(t, d.Data("image/png"), "the source is not asked after invalidation")
	assert.Equal(t, []string{fyne.MimeTypeText, "image/png"}, d.Types())
}

func TestLazyData_FallbackFormat(t *testing.T) {
	d := NewLazyData(NormalizeTypes([]string{"text/plain;charset=utf-8", "STRING"}), func(native string) []byte {
		if native == "STRING" {
			return []byte{'c', 0xe9} // Latin-1 "cé"
		}
		return nil // the preferred format failed to transfer
	})
	assert.Equal(t, "cé", d.Text())
}

func TestLazyData_HidesSessionType(t *testing.T) {
	d := NewLazyData(NormalizeTypes([]string{"text/plain", SessionType()}), func(string) []byte { return nil })
	assert.Equal(t, []string{fyne.MimeTypeText}, d.Types())
}

func TestNormalizeTypes(t *testing.T) {
	offers := NormalizeTypes([]string{"TARGETS", "STRING", "text/plain", "UTF8_STRING", "text/plain;charset=utf-8",
		"TEXT", "text/uri-list", "x-special/gnome-copied-files", "text/html", "TIMESTAMP"})

	var natives []string
	for _, o := range offers {
		natives = append(natives, o.MIME+"="+o.Native)
	}
	assert.Equal(t, []string{
		"text/plain=text/plain;charset=utf-8",
		"text/plain=UTF8_STRING",
		"text/plain=text/plain",
		"text/plain=STRING",
		"text/plain=TEXT",
		"text/uri-list=text/uri-list",
		"x-special/gnome-copied-files=x-special/gnome-copied-files",
		"text/html=text/html",
	}, natives)
}

func TestSessionType(t *testing.T) {
	assert.True(t, IsSessionType(SessionType()))
	assert.True(t, IsSessionType("application/x-fyne-drag-session-0123"))
	assert.False(t, IsSessionType(fyne.MimeTypeText))

	assert.True(t, IsOwnDrag([]string{fyne.MimeTypeText, SessionType()}))
	assert.False(t, IsOwnDrag([]string{"application/x-fyne-drag-session-0123"}))
}
