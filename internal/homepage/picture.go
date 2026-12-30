package homepage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"slices"
)

// Pictures that arrive in other formats become a PNG (icons) or a JPEG (the
// background) made by hearthd: nothing but pixels is kept.

// decodeBounded decodes an image of at most maxPixels, whose size is read
// before any pixel is.
func decodeBounded(b []byte, maxPixels int, config func(*bytes.Reader) (image.Config, error), decode func(*bytes.Reader) (image.Image, error)) (image.Image, error) {
	c, err := config(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if c.Width < 1 || c.Height < 1 || c.Width > 1<<14 || c.Height > 1<<14 || c.Width*c.Height > maxPixels {
		return nil, errors.New("the picture is too large")
	}
	return decode(bytes.NewReader(b))
}

func decodePNG(b []byte, maxPixels int) (image.Image, error) {
	return decodeBounded(b, maxPixels, func(r *bytes.Reader) (image.Config, error) { return png.DecodeConfig(r) }, func(r *bytes.Reader) (image.Image, error) { return png.Decode(r) })
}

func decodeJPEG(b []byte, maxPixels int) (image.Image, error) {
	return decodeBounded(b, maxPixels, func(r *bytes.Reader) (image.Config, error) { return jpeg.DecodeConfig(r) }, func(r *bytes.Reader) (image.Image, error) { return jpeg.Decode(r) })
}

func isPNG(b []byte) bool  { return bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) }
func isJPEG(b []byte) bool { return bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}) }

const maxIconPixels = 1 << 20

// toPNG turns a JPEG, a GIF's first picture or an ICO's best one into a PNG.
// ok is false for anything else.
func toPNG(b []byte) (out []byte, ok bool) {
	var img image.Image
	var err error
	switch {
	case isJPEG(b):
		img, err = decodeJPEG(b, maxIconPixels)
	case bytes.HasPrefix(b, []byte("GIF8")):
		img, err = decodeBounded(b, maxIconPixels, func(r *bytes.Reader) (image.Config, error) { return gif.DecodeConfig(r) }, func(r *bytes.Reader) (image.Image, error) { return gif.Decode(r) })
	case bytes.HasPrefix(b, []byte{0, 0, 1, 0}):
		img, err = decodeICO(b)
	default:
		return nil, false
	}
	if err != nil {
		return nil, false
	}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil || buf.Len() > MaxIcon {
		return nil, false
	}
	return buf.Bytes(), true
}

var errICO = errors.New("not an icon file Hearth reads")

// decodeICO reads the largest picture of an ICO file: a PNG, or an
// uncompressed bitmap with 1, 4, 8, 24 or 32 bits a pixel.
func decodeICO(b []byte) (image.Image, error) {
	if len(b) < 6 {
		return nil, errICO
	}
	n := int(binary.LittleEndian.Uint16(b[4:]))
	if n < 1 || n > 64 || len(b) < 6+16*n {
		return nil, errICO
	}
	type entry struct {
		side, bits int
		data       []byte
	}
	var list []entry
	for i := range n {
		e := b[6+16*i:]
		side := int(e[0])
		if side == 0 {
			side = 256
		}
		size, off := uint64(binary.LittleEndian.Uint32(e[8:])), uint64(binary.LittleEndian.Uint32(e[12:]))
		if off+size > uint64(len(b)) || size < 40 {
			continue
		}
		list = append(list, entry{side, int(binary.LittleEndian.Uint16(e[6:])), b[off : off+size]})
	}
	slices.SortStableFunc(list, func(x, y entry) int {
		if x.side != y.side {
			return y.side - x.side
		}
		return y.bits - x.bits
	})
	for _, e := range list {
		if isPNG(e.data) {
			if img, err := decodePNG(e.data, maxIconPixels); err == nil {
				return img, nil
			}
		} else if img := decodeDIB(e.data); img != nil {
			return img, nil
		}
	}
	return nil, errICO
}

// decodeDIB reads the bitmap of an ICO entry: a 40-byte header, a palette,
// the colours bottom up, then one bit a pixel that says what is see-through.
func decodeDIB(b []byte) image.Image {
	head := int(binary.LittleEndian.Uint32(b))
	w, h := int(int32(binary.LittleEndian.Uint32(b[4:]))), int(int32(binary.LittleEndian.Uint32(b[8:])))/2 // #nosec G115 -- a negative size is refused below
	bits, compression, used := int(binary.LittleEndian.Uint16(b[14:])), binary.LittleEndian.Uint32(b[16:]), int(binary.LittleEndian.Uint32(b[32:]))
	if head != 40 || w < 1 || h < 1 || w > 256 || h > 256 || compression != 0 {
		return nil
	}
	colours := 0
	switch bits {
	case 1, 4, 8:
		if colours = 1 << bits; used > 0 && used < colours {
			colours = used
		}
	case 24, 32:
	default:
		return nil
	}
	stride, maskStride := (w*bits+31)/32*4, (w+31)/32*4
	start := head + 4*colours
	mask := start + stride*h
	if len(b) < mask {
		return nil
	}
	hasMask := len(b) >= mask+maskStride*h
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	seen := false // a 32-bit picture whose alpha is all zero has none
	for y := range h {
		row := b[start+stride*(h-1-y):]
		for x := range w {
			var p []byte
			a := byte(255)
			switch bits {
			case 32:
				p = row[4*x : 4*x+4]
				a = p[3]
				seen = seen || a != 0
			case 24:
				p = row[3*x : 3*x+3]
			default:
				i := int(row[x*bits/8]) >> (8 - bits - x*bits%8) & (1<<bits - 1)
				if i >= colours {
					return nil
				}
				p = b[head+4*i : head+4*i+3]
			}
			if bits != 32 && hasMask && b[mask+maskStride*(h-1-y)+x/8]>>(7-x%8)&1 == 1 {
				a = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{R: p[2], G: p[1], B: p[0], A: a})
		}
	}
	if bits == 32 && !seen {
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
	}
	return img
}

// Limits of the picture behind the Launcher. The page makes it this small
// before it sends it, so that hearthd never holds a camera's full picture.
const (
	MaxBackground       = 1 << 20
	maxBackgroundPixels = 1920 * 1200
)

// CheckBackground decodes a PNG or JPEG and encodes it anew.
func CheckBackground(b []byte) ([]byte, error) {
	if len(b) == 0 || len(b) > MaxBackground {
		return nil, errors.New("the picture must be at most 1 MiB")
	}
	var img image.Image
	var err error
	switch {
	case isPNG(b):
		img, err = decodePNG(b, maxBackgroundPixels)
	case isJPEG(b):
		img, err = decodeJPEG(b, maxBackgroundPixels)
	default:
		err = errors.New("unknown format")
	}
	if err != nil {
		return nil, errors.New("not a PNG or JPEG of at most 1920×1200")
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 82}); err != nil {
		return nil, errors.New("the picture could not be converted")
	}
	return out.Bytes(), nil
}
