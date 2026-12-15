//go:build !no_native_dnd && (windows || ((linux || freebsd || openbsd || netbsd) && !wasm && !test_web_driver && (wayland || !x11)))

package glfw

import "image"

// Helpers for the native drag images on Wayland and Windows.

// previewPixels scales a preview image down to at most maxPixels in either
// dimension for a native drag icon. It returns nil when there is no preview.
func previewPixels(img image.Image, maxPixels int) *image.RGBA {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil
	}

	ratio := 1.0
	if m := max(b.Dx(), b.Dy()); m > maxPixels {
		ratio = float64(maxPixels) / float64(m)
	}
	w, h := max(1, int(float64(b.Dx())*ratio)), max(1, int(float64(b.Dy())*ratio))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := b.Min.Y + min(b.Dy()-1, int(float64(y)/ratio))
		for x := 0; x < w; x++ {
			sx := b.Min.X + min(b.Dx()-1, int(float64(x)/ratio))
			dst.Set(x, y, img.At(sx, sy))
		}
	}
	return dst
}

// argbPixels converts an image to premultiplied 32 bit pixels in B, G, R, A
// byte order: ARGB8888 on Wayland, a 32 bit DIB on Windows.
func argbPixels(img *image.RGBA) []byte {
	b := img.Rect
	out := make([]byte, 0, b.Dx()*b.Dy()*4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			i := img.PixOffset(x, y)
			r, g, bl, a := img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3]
			out = append(out, bl, g, r, a) // image.RGBA is already premultiplied
		}
	}
	return out
}
