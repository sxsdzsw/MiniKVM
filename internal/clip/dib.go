package clip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
)

// PNGToDIB converts a PNG byte slice into a 32-bit BGRA Windows BITMAPINFOHEADER (CF_DIB).
func PNGToDIB(pngData []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("empty image")
	}

	const headerSize = 40
	pixelBytes := w * h * 4
	buf := make([]byte, headerSize+pixelBytes)

	// BITMAPINFOHEADER (40 bytes)
	binary.LittleEndian.PutUint32(buf[0:4], headerSize)         // biSize
	binary.LittleEndian.PutUint32(buf[4:8], uint32(w))          // biWidth
	binary.LittleEndian.PutUint32(buf[8:12], uint32(h))         // biHeight (positive = bottom-up)
	binary.LittleEndian.PutUint16(buf[12:14], 1)                // biPlanes
	binary.LittleEndian.PutUint16(buf[14:16], 32)               // biBitCount (BGRA)
	binary.LittleEndian.PutUint32(buf[16:20], 0)                // biCompression = BI_RGB
	binary.LittleEndian.PutUint32(buf[20:24], uint32(pixelBytes)) // biSizeImage

	// Bottom-up BGRA scanlines
	off := headerSize
	for y := b.Max.Y - 1; y >= b.Min.Y; y-- {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			buf[off] = c.B
			buf[off+1] = c.G
			buf[off+2] = c.R
			buf[off+3] = c.A
			off += 4
		}
	}
	return buf, nil
}

// DIBToPNG converts an uncompressed 24-bit or 32-bit Windows CF_DIB payload into PNG bytes.
func DIBToPNG(dib []byte) ([]byte, error) {
	if len(dib) < 40 {
		return nil, errors.New("dib too short")
	}
	hdrSize := int(binary.LittleEndian.Uint32(dib[0:4]))
	if hdrSize < 40 || hdrSize > len(dib) {
		return nil, errors.New("invalid dib header size")
	}
	w := int(int32(binary.LittleEndian.Uint32(dib[4:8])))
	hRaw := int(int32(binary.LittleEndian.Uint32(dib[8:12])))
	bpp := int(binary.LittleEndian.Uint16(dib[14:16]))
	comp := binary.LittleEndian.Uint32(dib[16:20])

	if w <= 0 || hRaw == 0 {
		return nil, errors.New("invalid dib dimensions")
	}
	// BI_RGB (0) or BI_BITFIELDS (3) for 32-bit
	if comp != 0 && !(comp == 3 && bpp == 32) {
		return nil, errors.New("unsupported dib compression")
	}
	if bpp != 24 && bpp != 32 {
		return nil, errors.New("unsupported dib bit depth")
	}

	topDown := hRaw < 0
	h := hRaw
	if topDown {
		h = -h
	}

	// Skip 12-byte bitfields masks when BI_BITFIELDS and header is 40 bytes
	pixelOffset := hdrSize
	if comp == 3 && hdrSize == 40 {
		pixelOffset += 12
	}

	stride := ((w*bpp + 31) / 32) * 4
	if pixelOffset+stride*h > len(dib) {
		return nil, errors.New("dib pixel buffer truncated")
	}

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for row := 0; row < h; row++ {
		dstY := h - 1 - row
		if topDown {
			dstY = row
		}
		rowStart := pixelOffset + row*stride
		for x := 0; x < w; x++ {
			if bpp == 32 {
				p := rowStart + x*4
				a := dib[p+3]
				if a == 0 {
					a = 255
				}
				img.SetNRGBA(x, dstY, color.NRGBA{
					R: dib[p+2],
					G: dib[p+1],
					B: dib[p],
					A: a,
				})
			} else {
				p := rowStart + x*3
				img.SetNRGBA(x, dstY, color.NRGBA{
					R: dib[p+2],
					G: dib[p+1],
					B: dib[p],
					A: 255,
				})
			}
		}
	}

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
