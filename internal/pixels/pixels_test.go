package pixels

import (
	"image"
	"image/color"
	"testing"
)

func solid(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestBGRAOrderAndPremultiply(t *testing.T) {
	img := solid(1, 1, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
	straight := BGRA(img, 1, 1, false)
	if want := []byte{50, 100, 200, 128}; string(straight) != string(want) {
		t.Errorf("straight = %v, want %v", straight, want)
	}
	pre := BGRA(img, 1, 1, true)
	if want := []byte{25, 50, 100, 128}; string(pre) != string(want) {
		t.Errorf("premultiplied = %v, want %v", pre, want)
	}
}

func TestScaleKeepsSolidColour(t *testing.T) {
	c := color.NRGBA{R: 10, G: 20, B: 30, A: 255}
	for _, size := range [][2]int{{16, 16}, {20, 20}, {64, 64}, {24, 12}} {
		out := Scale(solid(36, 36, c), size[0], size[1])
		for y := 0; y < size[1]; y++ {
			for x := 0; x < size[0]; x++ {
				if got := out.NRGBAAt(x, y); got != c {
					t.Fatalf("%v: pixel %d,%d = %v, want %v", size, x, y, got, c)
				}
			}
		}
	}
}

// A transparent neighbour must not darken the edge: its colour is black, but
// with alpha 0 it has no weight.
func TestScaleNoDarkFringe(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	img.SetNRGBA(1, 0, color.NRGBA{}) // transparent black
	out := Scale(img, 3, 1)
	mid := out.NRGBAAt(1, 0)
	if mid.A == 0 || mid.A == 255 {
		t.Fatalf("middle alpha %d, want a blend", mid.A)
	}
	if mid.R != 255 || mid.G != 255 || mid.B != 255 {
		t.Errorf("middle colour %v darkened by the transparent pixel", mid)
	}
}

func TestBGRASize(t *testing.T) {
	if got := len(BGRA(solid(36, 36, color.NRGBA{A: 255}), 16, 16, false)); got != 16*16*4 {
		t.Fatalf("len = %d", got)
	}
}

func TestFitKeepsAspect(t *testing.T) {
	wide := solid(40, 20, color.NRGBA{R: 255, A: 255})
	out := Fit(wide, 16)
	if out.Bounds() != image.Rect(0, 0, 16, 16) {
		t.Fatalf("bounds %v", out.Bounds())
	}
	// 16×8 content centred: rows 0-3 and 12-15 transparent, 4-11 opaque.
	for y, wantA := range map[int]uint8{0: 0, 3: 0, 4: 255, 11: 255, 12: 0, 15: 0} {
		if a := out.NRGBAAt(8, y).A; a != wantA {
			t.Errorf("row %d alpha %d, want %d", y, a, wantA)
		}
	}
}

func TestARGBOrder(t *testing.T) {
	img := solid(1, 1, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
	if got, want := ARGB(img, 1, 1), []byte{128, 200, 100, 50}; string(got) != string(want) {
		t.Errorf("ARGB = %v, want %v", got, want)
	}
}
