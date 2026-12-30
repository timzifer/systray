package systray

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestIconLayers(t *testing.T) {
	a := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	if _, err := IconLayers(nil, nil); err == nil {
		t.Error("nil template accepted")
	}
	if _, err := IconLayers(a, image.NewNRGBA(image.Rect(0, 0, 4, 5))); err == nil {
		t.Error("layers of different size accepted")
	}
	icon, err := IconLayers(a, nil)
	if err != nil || icon.IsZero() || icon.layers.overlay != nil {
		t.Errorf("template alone: %v, %+v", err, icon)
	}
	if icon.Template().template {
		t.Error("Template marked a layered icon")
	}
}

// TestIconLayersComposed checks the image other platforms and menu items
// show: the template layer as it is, the overlay on top, and the template's
// alpha as the mask.
func TestIconLayersComposed(t *testing.T) {
	tmpl := image.NewNRGBA(image.Rect(10, 10, 12, 11)) // bounds need not start at 0
	tmpl.Set(10, 10, color.NRGBA{A: 0x80})
	tmpl.Set(11, 10, color.Black)
	ov := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	ov.Set(1, 0, color.NRGBA{B: 0xff, A: 0xff})
	icon, err := IconLayers(tmpl, ov)
	if err != nil {
		t.Fatal(err)
	}
	if got := icon.layers.mask; !bytes.Equal(got, []byte{0x80, 0xff}) {
		t.Errorf("mask = %x", got)
	}
	img, err := png.Decode(bytes.NewReader(icon.png))
	if err != nil {
		t.Fatal(err)
	}
	if c := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA); c != (color.NRGBA{A: 0x80}) {
		t.Errorf("composed (0,0) = %v, want the template", c)
	}
	if c := color.NRGBAModel.Convert(img.At(1, 0)).(color.NRGBA); c != (color.NRGBA{B: 0xff, A: 0xff}) {
		t.Errorf("composed (1,0) = %v, want the overlay", c)
	}
}

// TestTinted: on Windows a template image is black on a light taskbar and white on a dark one; an
// overlay and an ordinary icon keep their colours.
func TestTinted(t *testing.T) {
	src := image.NewNRGBA(image.Rect(5, 5, 7, 6)) // half of it transparent, half red
	src.Set(6, 5, color.NRGBA{R: 0xff, A: 0xff})
	plain, err := IconImage(src)
	if err != nil {
		t.Fatal(err)
	}
	ov := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	ov.Set(0, 0, color.NRGBA{G: 0xff, A: 0xff})
	layered, err := IconLayers(src, ov)
	if err != nil {
		t.Fatal(err)
	}
	var (
		none  = color.NRGBA{}
		red   = color.NRGBA{R: 0xff, A: 0xff}
		green = color.NRGBA{G: 0xff, A: 0xff}
		black = color.NRGBA{A: 0xff}
		white = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	)
	for _, c := range []struct {
		name  string
		icon  Icon
		light bool
		want  [2]color.NRGBA
	}{
		{"plain, light", plain, true, [2]color.NRGBA{none, red}},
		{"plain, dark", plain, false, [2]color.NRGBA{none, red}},
		{"template, light", plain.Template(), true, [2]color.NRGBA{none, black}},
		{"template, dark", plain.Template(), false, [2]color.NRGBA{none, white}},
		{"layers, light", layered, true, [2]color.NRGBA{green, black}},
		{"layers, dark", layered, false, [2]color.NRGBA{green, white}},
	} {
		img := c.icon.tinted(src, c.light)
		b := img.Bounds()
		for x, want := range c.want {
			if got := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y)); got != want {
				t.Errorf("%s: pixel %d is %v, want %v", c.name, x, got, want)
			}
		}
	}
}
