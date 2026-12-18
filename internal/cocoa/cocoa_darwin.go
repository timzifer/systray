//go:build darwin

// Package cocoa is the part of AppKit only the tray needs: the generated
// table of status item classes and selectors (zsymbols_darwin.go), its
// verification, and NSApp without creating it. Menus, images, coordinates,
// main-thread dispatch and the run loop come from github.com/timzifer/appkit.
package cocoa

import (
	"fmt"
	"structs"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const appKitPath = "/System/Library/Frameworks/AppKit.framework/AppKit"

var (
	bindOnce sync.Once
	bindErr  error
	nsAppVar uintptr // address of AppKit's NSApp global
)

// Bind loads AppKit, resolves every class and selector of symbols.txt and
// verifies that each listed class answers each listed selector. It is safe to
// call from any thread and any number of times; the first call decides.
func Bind() error {
	bindOnce.Do(func() { bindErr = bind() })
	return bindErr
}

func bind() error {
	if err := symbols.Resolve("systray (AppKit)", appKitPath); err != nil {
		return err
	}
	lib, err := purego.Dlopen(appKitPath, purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		return fmt.Errorf("systray: loading AppKit: %w", err)
	}
	if nsAppVar, err = purego.Dlsym(lib, "NSApp"); err != nil {
		return fmt.Errorf("systray: resolving NSApp: %w", err)
	}
	return nil
}

// NSApp returns the application object, or 0 if nobody created it yet. It
// never calls sharedApplication: only appkit creates NSApp, so that its
// class is the one every library in the process needs.
func NSApp() objc.ID {
	if nsAppVar == 0 {
		return 0
	}
	addr := nsAppVar
	return objc.ID(**(**uintptr)(unsafe.Pointer(&addr)))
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
