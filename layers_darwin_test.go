//go:build darwin

package systray

import (
	"image"
	"image/color"
	"testing"

	"github.com/ebitengine/purego/objc"

	"github.com/timzifer/appkit/mainthread"
	akobjc "github.com/timzifer/appkit/objc"

	"github.com/timzifer/systray/internal/cocoa"
)

var (
	selAppearanceNamed     = objc.RegisterName("appearanceNamed:")
	selPerformAsCurrent    = objc.RegisterName("performAsCurrentDrawingAppearance:")
	selWithCGContext       = objc.RegisterName("graphicsContextWithCGContext:flipped:")
	selSaveGraphicsState   = objc.RegisterName("saveGraphicsState")
	selRestoreGraphicState = objc.RegisterName("restoreGraphicsState")
	selSetCurrentContext   = objc.RegisterName("setCurrentContext:")
	selDrawInRect          = objc.RegisterName("drawInRect:")
)

// TestIconLayersDrawTime draws one layered NSImage in the light and in the
// dark appearance: the template layer must follow the appearance, the
// overlay must not, and both must keep their orientation.
func TestIconLayersDrawTime(t *testing.T) {
	const n = 8
	tmpl := image.NewNRGBA(image.Rect(0, 0, n, n))
	ov := image.NewNRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			if x < n/2 {
				tmpl.Set(x, y, color.Black) // left half
			}
			if x >= n/2 && y < n/2 {
				ov.Set(x, y, color.NRGBA{R: 0xff, A: 0xff}) // top right
			}
		}
	}
	icon, err := IconLayers(tmpl, ov)
	if err != nil {
		t.Fatal(err)
	}
	if err := cocoa.Bind(); err != nil {
		t.Fatal(err)
	}
	clsNSAppearance := objc.GetClass("NSAppearance") // AppKit is loaded now

	draw := func(appearance string) (pix []byte) {
		mainthread.Do(func() {
			akobjc.WithPool(func() {
				img := layeredNSImage(icon.layers, n)
				if img == 0 {
					t.Fatal("layeredNSImage = 0")
				}
				defer img.Send(cocoa.SelRelease)
				ctx := cocoa.NewRGBAContext(n, n)
				defer cocoa.ReleaseContext(ctx)

				gc := objc.ID(cocoa.ClsNSGraphicsContext).Send(selWithCGContext, uintptr(ctx), false)
				objc.ID(cocoa.ClsNSGraphicsContext).Send(selSaveGraphicsState)
				objc.ID(cocoa.ClsNSGraphicsContext).Send(selSetCurrentContext, gc)
				block := objc.NewBlock(func(objc.Block) {
					img.Send(selDrawInRect, cocoa.Rect{Size: cocoa.Size{Width: n, Height: n}})
				})
				objc.ID(clsNSAppearance).Send(selAppearanceNamed, akobjc.NSString(appearance)).
					Send(selPerformAsCurrent, block)
				block.Release()
				objc.ID(cocoa.ClsNSGraphicsContext).Send(selRestoreGraphicState)
				pix = cocoa.ContextPixels(ctx, n, n)
			})
		})
		return pix
	}
	at := func(pix []byte, x, y int) color.RGBA {
		i := 4 * (y*n + x)
		return color.RGBA{pix[i], pix[i+1], pix[i+2], pix[i+3]}
	}

	light, dark := draw("NSAppearanceNameAqua"), draw("NSAppearanceNameDarkAqua")
	for name, pix := range map[string][]byte{"light": light, "dark": dark} {
		if c := at(pix, n-2, 1); c.R < 0xf0 || c.G > 0x10 || c.A < 0xf0 {
			t.Errorf("%s: overlay (top right) = %v, want red", name, c)
		}
		if c := at(pix, n-2, n-2); c.A != 0 {
			t.Errorf("%s: bottom right = %v, want transparent", name, c)
		}
	}
	l, d := at(light, 1, n-2), at(dark, 1, n-2)
	if l.A < 0x80 || d.A < 0x80 {
		t.Fatalf("template layer (left) light %v, dark %v: not drawn", l, d)
	}
	// Un-premultiplied: dark text on light, light text on dark.
	if lv, dv := int(l.R)*255/int(l.A), int(d.R)*255/int(d.A); lv > 0x40 || dv < 0xc0 {
		t.Errorf("template layer light %v, dark %v: not tinted for the appearance", l, d)
	}
}
