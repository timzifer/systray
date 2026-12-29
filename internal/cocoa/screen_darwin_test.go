//go:build darwin

package cocoa

import "testing"

func TestFlip(t *testing.T) {
	rect := func(x, y, w, h float64) Rect {
		return Rect{Origin: Point{X: x, Y: y}, Size: Size{Width: w, Height: h}}
	}
	for _, tt := range []struct {
		name     string
		in, want Rect
	}{
		{"icon in the menu bar", rect(1000, 876, 30, 24), rect(1000, 0, 30, 24)},
		{"bottom left corner", rect(0, 0, 10, 10), rect(0, 890, 10, 10)},
		{"screen above the primary one", rect(0, 1000, 10, 10), rect(0, -110, 10, 10)},
		{"screen below the primary one", rect(0, -100, 10, 10), rect(0, 990, 10, 10)},
	} {
		if got := flip(tt.in, 900); got != tt.want {
			t.Errorf("%s: flip(%v) = %v, want %v", tt.name, tt.in, got, tt.want)
		}
	}
}
