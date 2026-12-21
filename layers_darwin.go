//go:build darwin

package systray

import (
	"runtime"

	"github.com/ebitengine/purego/objc"

	akobjc "github.com/timzifer/appkit/objc"

	"github.com/timzifer/systray/internal/cocoa"
)

const nsImageCacheNever = 3

// cgLayers are the layers of an IconLayers icon as CoreGraphics images,
// made once per icon so that drawing allocates nothing of its own.
type cgLayers struct {
	mask    cocoa.CGImage // DeviceGray, the template layer's alpha
	overlay cocoa.CGImage // 0 without an overlay
}

func (l cgLayers) release() {
	if l.mask != 0 {
		cocoa.CGImageRelease(l.mask)
	}
	if l.overlay != 0 {
		cocoa.CGImageRelease(l.overlay)
	}
}

// layeredNSImage returns a retained NSImage of height points that AppKit
// draws through a handler: each time the status item's button draws, the
// template layer is filled with labelColor as the current drawing
// appearance resolves it, then the overlay goes on top. It returns 0 if
// CoreGraphics refuses the layers. Main thread only.
func layeredNSImage(l *iconLayers, height float64) objc.ID {
	cg := cgLayers{mask: cocoa.NewMask(l.w, l.h, l.mask)}
	if l.overlay != nil {
		cg.overlay = cocoa.NewImage(l.w, l.h, l.overlay)
	}
	if cg.mask == 0 || (l.overlay != nil && cg.overlay == 0) {
		cg.release()
		return 0
	}
	// The block owns d; AppKit releases the block with the image, purego
	// then forgets the closure and the cleanup releases the CGImages.
	d := &cg
	runtime.AddCleanup(d, cgLayers.release, cg)
	block := objc.NewBlock(func(_ objc.Block, dst cocoa.Rect) bool { return d.draw(dst) })
	defer block.Release()

	size := cocoa.Size{Width: float64(l.w) * height / float64(l.h), Height: height}
	var img objc.ID
	akobjc.WithPool(func() {
		img = objc.ID(cocoa.ClsNSImage).Send(cocoa.SelImageWithSizeFlippedDrawingHandler, size, false, block)
		if img == 0 {
			return
		}
		// A cached rendering would keep the appearance of its first draw.
		img.Send(cocoa.SelSetCacheMode, uint(nsImageCacheNever))
		img.Send(cocoa.SelRetain)
	})
	return img
}

// draw is the drawing handler. It runs on the main thread inside AppKit's
// drawing, with the current NSGraphicsContext set up for dst.
func (l *cgLayers) draw(dst cocoa.Rect) bool {
	gc := objc.ID(cocoa.ClsNSGraphicsContext).Send(cocoa.SelCurrentContext)
	if gc == 0 {
		return false
	}
	ctx := cocoa.CGContext(gc.Send(cocoa.SelCGContext))
	if ctx == 0 {
		return false
	}
	cocoa.CGContextSaveGState(ctx)
	cocoa.CGContextClipToMask(ctx, dst, l.mask)
	objc.ID(cocoa.ClsNSColor).Send(cocoa.SelLabelColor).Send(cocoa.SelSet)
	cocoa.CGContextFillRect(ctx, dst)
	cocoa.CGContextRestoreGState(ctx)
	if l.overlay != 0 {
		cocoa.CGContextDrawImage(ctx, dst, l.overlay)
	}
	return true
}
