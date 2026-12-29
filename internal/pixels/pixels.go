// Package pixels converts images into the raw pixel layouts native icon APIs
// take. It is pure Go, so the conversion is tested on every platform even
// where it is only used on one.
package pixels

import (
	"image"
	"image/color"
	"image/draw"
	"math"
)

// BGRA returns img scaled to w×h as top-down rows of 4-byte B, G, R, A
// pixels, the layout of a 32-bit Windows DIB. With premultiply the colour
// channels are multiplied by alpha (what AlphaBlend and menu bitmaps want);
// without, they are straight (what icon colour bitmaps want).
func BGRA(img image.Image, w, h int, premultiply bool) []byte {
	out := make([]byte, w*h*4)
	scaled, ok := img.(*image.NRGBA)
	if !ok || scaled.Bounds() != image.Rect(0, 0, w, h) {
		scaled = Scale(img, w, h)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := scaled.NRGBAAt(x, y)
			r, g, b := c.R, c.G, c.B
			if premultiply {
				r, g, b = mul(r, c.A), mul(g, c.A), mul(b, c.A)
			}
			i := (y*w + x) * 4
			out[i+0], out[i+1], out[i+2], out[i+3] = b, g, r, c.A
		}
	}
	return out
}

// ARGB returns img scaled to w×h as top-down rows of 4-byte A, R, G, B pixels
// with straight alpha: ARGB32 in network byte order, the layout of a
// StatusNotifierItem pixmap.
func ARGB(img image.Image, w, h int) []byte {
	bgra := BGRA(img, w, h, false)
	for i := 0; i < len(bgra); i += 4 {
		b, g, r, a := bgra[i], bgra[i+1], bgra[i+2], bgra[i+3]
		bgra[i], bgra[i+1], bgra[i+2], bgra[i+3] = a, r, g, b
	}
	return bgra
}

func mul(c, a uint8) uint8 { return uint8((uint16(c)*uint16(a) + 127) / 255) }

// Scale resizes img to w×h with bilinear filtering in premultiplied space,
// so transparent pixels do not bleed their colour into the edges. Equal
// sizes copy.
func Scale(img image.Image, w, h int) *image.NRGBA {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	if sw == 0 || sh == 0 || w == 0 || h == 0 {
		return dst
	}
	// Source in premultiplied float form.
	src := make([][4]float64, sw*sh)
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			c := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			a := float64(c.A) / 255
			src[y*sw+x] = [4]float64{float64(c.R) * a, float64(c.G) * a, float64(c.B) * a, float64(c.A)}
		}
	}
	at := func(x, y int) [4]float64 {
		x = min(max(x, 0), sw-1)
		y = min(max(y, 0), sh-1)
		return src[y*sw+x]
	}
	for y := 0; y < h; y++ {
		fy := (float64(y)+0.5)*float64(sh)/float64(h) - 0.5
		y0 := int(math.Floor(fy))
		ty := fy - float64(y0)
		for x := 0; x < w; x++ {
			fx := (float64(x)+0.5)*float64(sw)/float64(w) - 0.5
			x0 := int(math.Floor(fx))
			tx := fx - float64(x0)
			var p [4]float64
			for i := range p {
				top := at(x0, y0)[i]*(1-tx) + at(x0+1, y0)[i]*tx
				bot := at(x0, y0+1)[i]*(1-tx) + at(x0+1, y0+1)[i]*tx
				p[i] = top*(1-ty) + bot*ty
			}
			var c color.NRGBA
			c.A = clamp(p[3])
			if p[3] > 0 {
				k := 255 / p[3]
				c.R, c.G, c.B = clamp(p[0]*k), clamp(p[1]*k), clamp(p[2]*k)
			}
			dst.SetNRGBA(x, y, c)
		}
	}
	return dst
}

func clamp(f float64) uint8 {
	switch {
	case f <= 0:
		return 0
	case f >= 255:
		return 255
	}
	return uint8(f + 0.5)
}

// Fit scales img to fit a size×size square, keeping its aspect ratio, and
// centres it on a transparent canvas.
func Fit(img image.Image, size int) *image.NRGBA {
	b := img.Bounds()
	w, h := size, size
	if b.Dx() > b.Dy() && b.Dx() > 0 {
		h = max(1, size*b.Dy()/b.Dx())
	} else if b.Dy() > b.Dx() && b.Dy() > 0 {
		w = max(1, size*b.Dx()/b.Dy())
	}
	scaled := Scale(img, w, h)
	if w == size && h == size {
		return scaled
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, size, size))
	off := image.Pt((size-w)/2, (size-h)/2)
	draw.Draw(canvas, scaled.Bounds().Add(off), scaled, image.Point{}, draw.Src)
	return canvas
}
