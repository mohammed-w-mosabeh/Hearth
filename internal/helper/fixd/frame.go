package fixd

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
)

var errShortFrame = errors.New("the camera sent an incomplete picture")

// decodeFrame makes a picture of one raw frame. It copies: b is memory the
// driver writes to again.
func decodeFrame(pix uint32, w, h, stride int, b []byte) (image.Image, error) {
	switch pix {
	case pixMJPG:
		return jpeg.Decode(bytes.NewReader(withTables(b)))
	case pixYUYV:
		if w%2 != 0 {
			w--
		}
		stride = max(stride, w*2)
		if len(b) < stride*(h-1)+w*2 || w < 2 {
			return nil, errShortFrame
		}
		m := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio422)
		for y := range h {
			row := b[y*stride:]
			for x := 0; x < w; x += 2 {
				m.Y[y*m.YStride+x], m.Y[y*m.YStride+x+1] = full(row[x*2]), full(row[x*2+2])
				m.Cb[y*m.CStride+x/2], m.Cr[y*m.CStride+x/2] = fullC(row[x*2+1]), fullC(row[x*2+3])
			}
		}
		return m, nil
	case pixNV12, pixYU12:
		w, h = w&^1, h&^1
		stride = max(stride, w)
		if w < 2 || h < 2 || len(b) < stride*h*3/2 {
			return nil, errShortFrame
		}
		m := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
		for y := range h {
			for x := range w {
				m.Y[y*m.YStride+x] = full(b[y*stride+x])
			}
		}
		uv := b[stride*h:]
		for y := range h / 2 {
			for x := range w / 2 {
				i := y*m.CStride + x
				if pix == pixNV12 {
					m.Cb[i], m.Cr[i] = fullC(uv[y*stride+2*x]), fullC(uv[y*stride+2*x+1])
				} else {
					half := stride / 2
					m.Cb[i], m.Cr[i] = fullC(uv[y*half+x]), fullC(uv[half*h/2+y*half+x])
				}
			}
		}
		return m, nil
	}
	return nil, ErrNoFormat
}

// full stretches video range (16 to 235) to the full range JPEG uses.
func full(y byte) byte {
	return byte(min(255, max(0, (int(y)-16)*255/219))) // #nosec G115 -- bounded
}

// fullC is full for the colour channels (16 to 240, around 128).
func fullC(c byte) byte {
	return byte(min(255, max(0, (int(c)-128)*255/224+128))) // #nosec G115 -- bounded
}

// withTables adds the standard Huffman tables to a motion JPEG frame that
// leaves them out, as the format allows.
func withTables(b []byte) []byte {
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return b
	}
	for i := 2; i+4 <= len(b) && b[i] == 0xff; {
		switch b[i+1] {
		case 0xc4:
			return b
		case 0xda:
			out := make([]byte, 0, len(b)+len(huffman))
			out = append(out, b[:i]...)
			out = append(out, huffman...)
			return append(out, b[i:]...)
		}
		i += 2 + int(b[i+2])<<8 + int(b[i+3])
	}
	return b
}

// huffman is one DHT segment with the tables of JPEG's annex K.3, which
// Go's encoder writes too.
var huffman = func() []byte {
	var out bytes.Buffer
	if jpeg.Encode(&out, image.NewYCbCr(image.Rect(0, 0, 8, 8), image.YCbCrSubsampleRatio444), nil) != nil {
		return nil
	}
	b := out.Bytes()
	for i := 2; i+4 <= len(b); {
		n := 2 + int(b[i+2])<<8 + int(b[i+3])
		if b[i+1] == 0xc4 {
			return b[i : i+n]
		}
		i += n
	}
	return nil
}()
