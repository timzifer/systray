//go:build darwin

package cocoa

import "github.com/ebitengine/purego/objc"

// AppKit counts from the bottom left of the primary screen, y up; systray's
// Point and Rect from its top left, y down. The primary screen is the first
// of [NSScreen screens]. Everything here needs the main thread.

// primaryHeight is the height of the primary screen, 0 without screens.
func primaryHeight() float64 {
	first := objc.ID(ClsNSScreen).Send(SelScreens).Send(SelFirstObject)
	if first == 0 {
		return 0
	}
	return objc.Send[Rect](first, SelFrame).Size.Height
}

// FromAppKit converts a rectangle in AppKit's screen coordinates, such as
// -[NSWindow frame], to one whose origin is its top left corner.
func FromAppKit(r Rect) Rect { return flip(r, primaryHeight()) }

func flip(r Rect, height float64) Rect {
	r.Origin.Y = height - (r.Origin.Y + r.Size.Height)
	return r
}

// MouseLocation is where the pointer is now, from the top left.
func MouseLocation() Point {
	p := objc.Send[Point](objc.ID(ClsNSEvent), SelMouseLocation)
	p.Y = primaryHeight() - p.Y
	return p
}
