package systray

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

// Icon is an image for the tray or a menu item. The zero Icon means none.
type Icon struct {
	png      []byte
	template bool
	// layers is set by IconLayers; png then holds the composed image.
	layers *iconLayers
}

// iconLayers holds the two layers of IconLayers, prepared for drawing.
type iconLayers struct {
	w, h int
	// mask is the template layer's alpha, one byte per pixel, rows top
	// to bottom.
	mask []byte
	// overlay is the overlay in premultiplied RGBA, rows top to bottom;
	// nil without one.
	overlay []byte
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

// IconLayers returns a tray icon made of a template layer, tinted like any
// template image, and an overlay drawn as it is on top, e.g. a colored
// badge. Both layers must have the same size; a margin around the badge is
// simply transparent in the template layer. A nil overlay gives the
// template layer alone.
//
// On macOS the status item draws the icon at draw time: the template
// layer's alpha is filled with the menu bar's text color in the appearance
// the menu bar has at that moment (light, dark, dark over a dark wallpaper),
// then the overlay is drawn. The app needs no appearance detection.
//
// On Windows the template layer is black on a light taskbar and white on a
// dark one, and changes with it.
//
// Everywhere else, and in menu items, the icon is composed once: the
// template layer as it is, the overlay on top. Template has no effect on a
// layered icon.
func IconLayers(template, overlay image.Image) (Icon, error) {
	if template == nil {
		return Icon{}, errors.New("systray: IconLayers: nil template layer")
	}
	b := template.Bounds()
	if b.Empty() {
		return Icon{}, errors.New("systray: IconLayers: empty template layer")
	}
	if overlay != nil && overlay.Bounds().Size() != b.Size() {
		return Icon{}, errors.New("systray: IconLayers: the layers differ in size")
	}
	w, h := b.Dx(), b.Dy()
	l := &iconLayers{w: w, h: h}

	// The composed image doubles as the source of the template's alpha.
	composed := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(composed, composed.Bounds(), template, b.Min, draw.Src)
	l.mask = make([]byte, w*h)
	for i := range l.mask {
		l.mask[i] = composed.Pix[4*i+3]
	}
	if overlay != nil {
		ov := image.NewRGBA(image.Rect(0, 0, w, h)) // premultiplied
		draw.Draw(ov, ov.Bounds(), overlay, overlay.Bounds().Min, draw.Src)
		l.overlay = ov.Pix
		draw.Draw(composed, composed.Bounds(), ov, image.Point{}, draw.Over)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, composed); err != nil {
		return Icon{}, err
	}
	return Icon{png: buf.Bytes(), layers: l}, nil
}

// Template marks the icon as a template image: only its alpha channel
// counts. On macOS the menu bar tints it for light, dark and highlighted
// states; in the notification area of Windows it is black on a light taskbar
// and white on a dark one. Other platforms, and menus on Windows, show the
// icon as it is. It has no effect on an icon from IconLayers.
func (i Icon) Template() Icon {
	if i.layers == nil {
		i.template = true
	}
	return i
}

// tinted is img, the image of the icon, for a light or a dark bar: a
// template image, or a template layer, becomes black or white.
func (i Icon) tinted(img image.Image, light bool) image.Image {
	if !i.template && i.layers == nil {
		return img
	}
	ink := color.White
	if light {
		ink = color.Black
	}
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	if l := i.layers; l != nil {
		mask := &image.Alpha{Pix: l.mask, Stride: l.w, Rect: out.Rect}
		draw.DrawMask(out, out.Rect, image.NewUniform(ink), image.Point{}, mask, image.Point{}, draw.Src)
		if l.overlay != nil {
			draw.Draw(out, out.Rect, &image.RGBA{Pix: l.overlay, Stride: 4 * l.w, Rect: out.Rect}, image.Point{}, draw.Over)
		}
		return out
	}
	draw.DrawMask(out, out.Rect, image.NewUniform(ink), image.Point{}, img, b.Min, draw.Src)
	return out
}

// IsZero reports whether the icon is empty.
func (i Icon) IsZero() bool { return len(i.png) == 0 }
