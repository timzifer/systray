package systray

import (
	"bytes"
	"image"
	"image/png"
)

// Icon is an image for the tray or a menu item. The zero Icon means none.
type Icon struct {
	png      []byte
	template bool
}

// IconPNG returns an icon from PNG data.
func IconPNG(data []byte) Icon { return Icon{png: data} }

// IconImage returns an icon from an image.
func IconImage(img image.Image) (Icon, error) {
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return Icon{}, err
	}
	return Icon{png: b.Bytes()}, nil
}

// Template marks the icon as a template image on macOS: only its alpha
// channel counts, and the menu bar tints it for light, dark and highlighted
// states. Other platforms show the icon as it is.
func (i Icon) Template() Icon {
	i.template = true
	return i
}

// IsZero reports whether the icon is empty.
func (i Icon) IsZero() bool { return len(i.png) == 0 }
