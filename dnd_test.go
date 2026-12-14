package fyne_test

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	"github.com/stretchr/testify/assert"
)

func TestDragContent_AsData(t *testing.T) {
	file := storage.NewFileURI("/tmp/a b.txt")
	c := &fyne.DragContent{
		Text: "hello",
		URIs: []fyne.URI{file},
		Custom: map[string][]byte{
			"application/x-z": {3},
			"application/x-a": {1},
			"image/png":       {2},
		},
	}
	d := c.AsData()

	assert.Equal(t, []string{fyne.MimeTypeText, fyne.MimeTypeURIList, "application/x-a", "application/x-z", "image/png"}, d.Types())
	assert.Equal(t, "hello", d.Text())
	assert.Equal(t, []byte("hello"), d.Data(fyne.MimeTypeText))
	assert.Equal(t, []fyne.URI{file}, d.URIs())
	assert.Equal(t, "file:///tmp/a%20b.txt\r\n", string(d.Data(fyne.MimeTypeURIList)))
	assert.Equal(t, []byte{2}, d.Data("image/png"))
	assert.Nil(t, d.Data("text/html"))
}

func TestDragContent_AsData_Empty(t *testing.T) {
	d := (&fyne.DragContent{}).AsData()
	assert.Empty(t, d.Types())
	assert.Equal(t, "", d.Text())
	assert.Nil(t, d.URIs())
	assert.Nil(t, d.Data(fyne.MimeTypeText))
	assert.Nil(t, d.Data(fyne.MimeTypeURIList))

	var nilContent *fyne.DragContent
	assert.Empty(t, nilContent.AsData().Types())
}

func TestDragContent_AsData_CustomCannotShadowBuiltIn(t *testing.T) {
	d := (&fyne.DragContent{Custom: map[string][]byte{
		fyne.MimeTypeText:    []byte("ignored"),
		fyne.MimeTypeURIList: []byte("file:///ignored\r\n"),
		"text/html":          []byte("<b>kept</b>"),
	}}).AsData()

	assert.Equal(t, []string{"text/html"}, d.Types())
	assert.Equal(t, "", d.Text())
	assert.Nil(t, d.Data(fyne.MimeTypeText))
	assert.Nil(t, d.URIs())

	withText := (&fyne.DragContent{Text: "real", Custom: map[string][]byte{fyne.MimeTypeText: []byte("ignored")}}).AsData()
	assert.Equal(t, []string{fyne.MimeTypeText}, withText.Types(), "no duplicate types")
	assert.Equal(t, []byte("real"), withText.Data(fyne.MimeTypeText))
}

func TestDragAction_Mask(t *testing.T) {
	all := fyne.DragCopy | fyne.DragMove | fyne.DragLink
	assert.Equal(t, fyne.DragAction(7), all, "actions are distinct bits")
	assert.NotZero(t, all&fyne.DragMove)
	assert.Zero(t, fyne.DragCopy&fyne.DragMove)
}
