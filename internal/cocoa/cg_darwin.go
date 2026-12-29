//go:build darwin

package cocoa

import (
	"fmt"
	"unsafe"

	"github.com/ebitengine/purego"
)

const coreGraphicsPath = "/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics"

// CoreGraphics references; 0 is NULL.
type (
	CGContext    uintptr
	CGImage      uintptr
	cgColorSpace uintptr
)

// CGImage bitmap info.
const (
	cgImageAlphaNone              = 0
	cgImageAlphaPremultipliedLast = 1
)

// CoreGraphics functions, registered by Bind. Rects are CGRect, which has
// the layout of NSRect.
var (
	CGContextSaveGState    func(CGContext)
	CGContextRestoreGState func(CGContext)
	CGContextClipToMask    func(CGContext, Rect, CGImage)
	CGContextFillRect      func(CGContext, Rect)
	CGContextDrawImage     func(CGContext, Rect, CGImage)
	CGImageRelease         func(CGImage)

	cgColorSpaceCreateDeviceGray  func() cgColorSpace
	cgColorSpaceCreateWithName    func(name uintptr) cgColorSpace
	cgColorSpaceRelease           func(cgColorSpace)
	cgBitmapContextCreate         func(data unsafe.Pointer, w, h, bpc, bpr uintptr, cs cgColorSpace, info uint32) CGContext
	cgBitmapContextGetData        func(CGContext) unsafe.Pointer
	cgBitmapContextGetBytesPerRow func(CGContext) uintptr
	cgBitmapContextCreateImage    func(CGContext) CGImage
	cgContextRelease              func(CGContext)

	kCGColorSpaceSRGB uintptr // CFStringRef
)

func bindCoreGraphics() error {
	lib, err := purego.Dlopen(coreGraphicsPath, purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		return fmt.Errorf("systray (CoreGraphics): loading %s: %w", coreGraphicsPath, err)
	}
	fns := []struct {
		ptr  any
		name string
	}{
		{&CGContextSaveGState, "CGContextSaveGState"},
		{&CGContextRestoreGState, "CGContextRestoreGState"},
		{&CGContextClipToMask, "CGContextClipToMask"},
		{&CGContextFillRect, "CGContextFillRect"},
		{&CGContextDrawImage, "CGContextDrawImage"},
		{&CGImageRelease, "CGImageRelease"},
		{&cgColorSpaceCreateDeviceGray, "CGColorSpaceCreateDeviceGray"},
		{&cgColorSpaceCreateWithName, "CGColorSpaceCreateWithName"},
		{&cgColorSpaceRelease, "CGColorSpaceRelease"},
		{&cgBitmapContextCreate, "CGBitmapContextCreate"},
		{&cgBitmapContextGetData, "CGBitmapContextGetData"},
		{&cgBitmapContextGetBytesPerRow, "CGBitmapContextGetBytesPerRow"},
		{&cgBitmapContextCreateImage, "CGBitmapContextCreateImage"},
		{&cgContextRelease, "CGContextRelease"},
	}
	var missing []string
	for _, fn := range fns {
		if _, err := purego.Dlsym(lib, fn.name); err != nil {
			missing = append(missing, fn.name)
		}
	}
	srgb, err := purego.Dlsym(lib, "kCGColorSpaceSRGB")
	if err != nil {
		missing = append(missing, "kCGColorSpaceSRGB")
	}
	if len(missing) > 0 {
		return fmt.Errorf("systray (CoreGraphics): missing %v", missing)
	}
	for _, fn := range fns {
		purego.RegisterLibFunc(fn.ptr, lib, fn.name)
	}
	// srgb is the address of a C global (a CFStringRef), not Go memory.
	kCGColorSpaceSRGB = **(**uintptr)(unsafe.Pointer(&srgb))
	return nil
}

// NewMask returns an 8-bit DeviceGray image without alpha, for
// CGContextClipToMask, from one byte per pixel, rows top to bottom; 0 if
// CoreGraphics refuses. The caller releases it.
func NewMask(w, h int, gray []byte) CGImage {
	cs := cgColorSpaceCreateDeviceGray()
	defer cgColorSpaceRelease(cs)
	return newImage(w, h, 1, gray, cs, cgImageAlphaNone)
}

// NewImage returns an sRGB image from premultiplied RGBA, rows top to
// bottom; 0 if CoreGraphics refuses. The caller releases it.
func NewImage(w, h int, rgba []byte) CGImage {
	cs := cgColorSpaceCreateWithName(kCGColorSpaceSRGB)
	defer cgColorSpaceRelease(cs)
	return newImage(w, h, 4, rgba, cs, cgImageAlphaPremultipliedLast)
}

// newImage copies pix into a bitmap context CoreGraphics allocates and
// makes an image of it, so no Go memory is handed to C.
func newImage(w, h, bytesPerPixel int, pix []byte, cs cgColorSpace, info uint32) CGImage {
	if w <= 0 || h <= 0 || len(pix) != w*h*bytesPerPixel || cs == 0 {
		return 0
	}
	ctx := cgBitmapContextCreate(nil, uintptr(w), uintptr(h), 8, 0, cs, info)
	if ctx == 0 {
		return 0
	}
	defer cgContextRelease(ctx)
	data, bpr := cgBitmapContextGetData(ctx), int(cgBitmapContextGetBytesPerRow(ctx))
	if data == nil || bpr < w*bytesPerPixel {
		return 0
	}
	dst := unsafe.Slice((*byte)(data), bpr*h)
	row := w * bytesPerPixel
	for y := range h {
		copy(dst[y*bpr:y*bpr+row], pix[y*row:(y+1)*row])
	}
	return cgBitmapContextCreateImage(ctx)
}

// NewRGBAContext returns a w×h premultiplied sRGB bitmap context, for tests
// that draw an image and look at the pixels; 0 if CoreGraphics refuses.
// Release it with ReleaseContext.
func NewRGBAContext(w, h int) CGContext {
	cs := cgColorSpaceCreateWithName(kCGColorSpaceSRGB)
	defer cgColorSpaceRelease(cs)
	return cgBitmapContextCreate(nil, uintptr(w), uintptr(h), 8, 0, cs, cgImageAlphaPremultipliedLast)
}

// ContextPixels copies the premultiplied RGBA pixels of a context from
// NewRGBAContext, rows top to bottom.
func ContextPixels(ctx CGContext, w, h int) []byte {
	data, bpr := cgBitmapContextGetData(ctx), int(cgBitmapContextGetBytesPerRow(ctx))
	src := unsafe.Slice((*byte)(data), bpr*h)
	out := make([]byte, 0, 4*w*h)
	for y := range h {
		out = append(out, src[y*bpr:y*bpr+4*w]...)
	}
	return out
}

// ReleaseContext releases a context from NewRGBAContext.
func ReleaseContext(ctx CGContext) { cgContextRelease(ctx) }
