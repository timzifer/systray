//go:build darwin

// Package cocoa is the part of AppKit only the tray needs: the generated
// table of status item classes and selectors (zsymbols_darwin.go), its
// verification, and the few CoreGraphics functions IconLayers draws with.
// NSApp, menus, images, coordinates, main-thread dispatch and the run loop
// come from github.com/timzifer/appkit.
package cocoa

import (
	"structs"
	"sync"
)

const appKitPath = "/System/Library/Frameworks/AppKit.framework/AppKit"

var (
	bindOnce sync.Once
	bindErr  error
)

// Bind loads AppKit, resolves every class and selector of symbols.txt and
// verifies that each listed class answers each listed selector; it also
// registers the CoreGraphics functions of cg_darwin.go. It is safe to
// call from any thread and any number of times; the first call decides.
func Bind() error {
	bindOnce.Do(func() { bindErr = bind() })
	return bindErr
}

func bind() error {
	if err := symbols.Resolve("systray (AppKit)", appKitPath); err != nil {
		return err
	}
	return bindCoreGraphics()
}

// Point is NSPoint.
type Point struct {
	_    structs.HostLayout
	X, Y float64
}

// Size is NSSize.
type Size struct {
	_             structs.HostLayout
	Width, Height float64
}

// Rect is NSRect.
type Rect struct {
	_      structs.HostLayout
	Origin Point
	Size   Size
}
