//go:build windows

package platform

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"math/bits"
)

const (
	dibBiRGB       = 0
	dibBiBitfields = 3
	dibBiAlphaBits = 6
	dibHeaderSize  = 40
)

// dibToPNG decodes a Windows clipboard DIB (BITMAPINFOHEADER / V4 / V5) into PNG.
func dibToPNG(data []byte) ([]byte, error) {
	if len(data) < dibHeaderSize {
		return nil, errors.New("dib: header too small")
	}
	headerSize := int(binary.LittleEndian.Uint32(data[0:4]))
	if headerSize < dibHeaderSize || headerSize > len(data) {
		return nil, errors.New("dib: invalid header size")
	}
	width := int(int32(binary.LittleEndian.Uint32(data[4:8])))
	rawHeight := int(int32(binary.LittleEndian.Uint32(data[8:12])))
	bitCount := int(binary.LittleEndian.Uint16(data[14:16]))
	compression := binary.LittleEndian.Uint32(data[16:20])
	topDown := rawHeight < 0
	height := rawHeight
	if topDown {
		height = -height
	}
	if width <= 0 || height <= 0 {
		return nil, errors.New("dib: invalid dimensions")
	}
	// Sanity guard against malformed headers claiming gigantic images.
	if int64(width)*int64(height) > 64_000_000 {
		return nil, errors.New("dib: dimensions exceed limit")
	}
	switch {
	case compression == dibBiRGB && (bitCount == 1 || bitCount == 4 || bitCount == 8 || bitCount == 16 || bitCount == 24 || bitCount == 32):
	case compression == dibBiBitfields && (bitCount == 16 || bitCount == 32):
	case compression == dibBiAlphaBits && bitCount == 32:
	default:
		return nil, errors.New("dib: unsupported pixel format")
	}

	masksStart := headerSize
	if headerSize >= 52 {
		masksStart = 40
	}
	readMask := func(offset int) uint32 {
		if masksStart+offset+4 > len(data) {
			return 0
		}
		return binary.LittleEndian.Uint32(data[masksStart+offset : masksStart+offset+4])
	}
	var redMask, greenMask, blueMask, alphaMask uint32
	masksEnd := masksStart
	if compression == dibBiBitfields || compression == dibBiAlphaBits {
		redMask, greenMask, blueMask = readMask(0), readMask(4), readMask(8)
		maskBytes := 12
		if compression == dibBiAlphaBits {
			alphaMask = readMask(12)
			maskBytes = 16
		} else if headerSize >= 56 {
			alphaMask = readMask(12)
		}
		masksEnd = masksStart + maskBytes
	}
	if bitCount == 16 && compression == dibBiRGB {
		redMask, greenMask, blueMask = 0x7c00, 0x03e0, 0x001f
	}

	pixelOffset := max(headerSize, masksEnd)
	var palette [][3]byte
	if compression == dibBiRGB && bitCount <= 8 {
		paletteEntries := int(binary.LittleEndian.Uint32(data[32:36]))
		if paletteEntries == 0 || paletteEntries > 1<<bitCount {
			paletteEntries = 1 << bitCount
		}
		if paletteEntries > (len(data)-pixelOffset)/4 {
			return nil, errors.New("dib: palette truncated")
		}
		palette = make([][3]byte, paletteEntries)
		for i := range palette {
			off := pixelOffset + i*4
			palette[i] = [3]byte{data[off+2], data[off+1], data[off]}
		}
		pixelOffset += paletteEntries * 4
	}
	stride := ((width*bitCount + 31) / 32) * 4
	if pixelOffset > len(data) || height > (len(data)-pixelOffset)/stride {
		return nil, errors.New("dib: pixel data truncated")
	}

	red := newMaskExtractor(redMask)
	green := newMaskExtractor(greenMask)
	blue := newMaskExtractor(blueMask)
	alpha := newMaskExtractor(alphaMask)
	hasAlpha := alphaMask != 0

	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	allAlphaZero := bitCount == 32 && compression == dibBiRGB
	for y := 0; y < height; y++ {
		srcY := y
		if !topDown {
			srcY = height - 1 - y
		}
		row := data[pixelOffset+srcY*stride : pixelOffset+srcY*stride+stride]
		dst := img.Pix[y*img.Stride : y*img.Stride+width*4]
		switch {
		case bitCount == 24:
			for x := 0; x < width; x++ {
				src, dstOff := x*3, x*4
				dst[dstOff] = row[src+2]
				dst[dstOff+1] = row[src+1]
				dst[dstOff+2] = row[src]
				dst[dstOff+3] = 255
			}
		case bitCount == 32 && compression == dibBiRGB:
			for x := 0; x < width; x++ {
				off := x * 4
				b, g, r, a := row[off], row[off+1], row[off+2], row[off+3]
				dst[off] = r
				dst[off+1] = g
				dst[off+2] = b
				dst[off+3] = a
				if a != 0 {
					allAlphaZero = false
				}
			}
		case bitCount == 32:
			for x := 0; x < width; x++ {
				off := x * 4
				value := binary.LittleEndian.Uint32(row[off : off+4])
				dst[off] = red.extract(value)
				dst[off+1] = green.extract(value)
				dst[off+2] = blue.extract(value)
				if hasAlpha {
					dst[off+3] = alpha.extract(value)
				} else {
					dst[off+3] = 255
				}
			}
		case bitCount == 16:
			for x := 0; x < width; x++ {
				off := x * 4
				value := uint32(binary.LittleEndian.Uint16(row[x*2 : x*2+2]))
				dst[off] = red.extract(value)
				dst[off+1] = green.extract(value)
				dst[off+2] = blue.extract(value)
				if hasAlpha {
					dst[off+3] = alpha.extract(value)
				} else {
					dst[off+3] = 255
				}
			}
		default:
			indexMask := (1 << bitCount) - 1
			for x := 0; x < width; x++ {
				off := x * 4
				bitIndex := x * bitCount
				shift := uint(8 - bitCount - (bitIndex & 7))
				index := int(row[bitIndex>>3]>>shift) & indexMask
				dst[off], dst[off+1], dst[off+2], dst[off+3] = 0, 0, 0, 255
				if index < len(palette) {
					dst[off] = palette[index][0]
					dst[off+1] = palette[index][1]
					dst[off+2] = palette[index][2]
				}
			}
		}
	}
	if allAlphaZero {
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

type maskExtractor struct {
	shift uint
	max   uint32
}

func newMaskExtractor(mask uint32) maskExtractor {
	if mask == 0 {
		return maskExtractor{}
	}
	shift := uint(bits.TrailingZeros32(mask))
	return maskExtractor{shift: shift, max: mask >> shift}
}

func (c maskExtractor) extract(value uint32) uint8 {
	if c.max == 0 {
		return 0
	}
	v := (value >> c.shift) & c.max
	if c.max == 0xff {
		return uint8(v)
	}
	return uint8((v*255 + c.max/2) / c.max)
}
