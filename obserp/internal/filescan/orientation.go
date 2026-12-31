package filescan

import (
	"bytes"
	"encoding/binary"
	"image"

	"golang.org/x/image/draw"
	"golang.org/x/image/math/f64"
)

// Return TIFF IFD0 without following any thumbnail or unrelated pointers.
func tiffDirectory(b []byte) (binary.ByteOrder, []byte, int) {
	if len(b) < 8 {
		return nil, nil, 0
	}
	var order binary.ByteOrder
	switch string(b[:4]) {
	case "II\x2a\x00":
		order = binary.LittleEndian
	case "MM\x00\x2a":
		order = binary.BigEndian
	default:
		return nil, nil, 0
	}
	pos := int64(order.Uint32(b[4:]))
	if pos < 8 || pos+2 > int64(len(b)) {
		return nil, nil, 0
	}
	end := pos + 2 + 12*int64(order.Uint16(b[pos:]))
	if end > int64(len(b)) {
		return nil, nil, 0
	}
	return order, b[pos+2 : end], int(end)
}

func exifOrientation(b []byte) uint16 {
	order, entries, _ := tiffDirectory(bytes.TrimPrefix(b, []byte("Exif\x00\x00")))
	for ; len(entries) > 0; entries = entries[12:] {
		if order.Uint16(entries) == 0x112 && order.Uint16(entries[2:]) == 3 && order.Uint32(entries[4:]) == 1 {
			return order.Uint16(entries[8:])
		}
	}
	return 1
}

// x/image/tiff only decodes the first page. Accept one strip-based directory
// with bounded metadata, and require the file to end at its last declared byte.
func singleTIFF(b []byte) bool {
	order, entries, next := tiffDirectory(b)
	if order == nil || next+4 > len(b) || order.Uint32(b[next:]) != 0 {
		return false
	}
	end := uint64(next + 4)
	width := [...]uint64{0, 1, 1, 2, 4, 8, 1, 1, 2, 4, 8, 4, 8}
	var offsets, sizes []uint32
	var lastTag uint16
	for ; len(entries) > 0; entries = entries[12:] {
		tag, typ := order.Uint16(entries), order.Uint16(entries[2:])
		count := order.Uint32(entries[4:])
		if tag <= lastTag || typ == 0 || int(typ) >= len(width) || count == 0 {
			return false
		}
		lastTag = tag
		data := entries[8:12]
		if n := uint64(count) * width[typ]; n > 4 {
			start := uint64(order.Uint32(data))
			if start+n > uint64(len(b)) {
				return false
			}
			data = b[start : start+n]
			end = max(end, start+n)
		}
		switch tag {
		case 322, 323, 324, 325, 330: // tiled image or SubIFDs
			return false
		case 273, 279: // StripOffsets and StripByteCounts
			if (typ != 3 && typ != 4) || count > maxImageDimension {
				return false
			}
			values := make([]uint32, count)
			for i := range values {
				if typ == 3 {
					values[i] = uint32(order.Uint16(data[i*2:]))
				} else {
					values[i] = order.Uint32(data[i*4:])
				}
			}
			if tag == 273 {
				offsets = values
			} else {
				sizes = values
			}
		}
	}
	if len(offsets) == 0 || len(offsets) != len(sizes) {
		return false
	}
	for i, start := range offsets {
		end = max(end, uint64(start)+uint64(sizes[i]))
	}
	return end == uint64(len(b))
}

func orientPhoto(img image.Image, orientation uint16) image.Image {
	if orientation < 2 || orientation > 8 {
		return img
	}
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	matrix := [...]f64.Aff3{
		2: {-1, 0, w, 0, 1, 0},
		3: {-1, 0, w, 0, -1, h},
		4: {1, 0, 0, 0, -1, h},
		5: {0, 1, 0, 1, 0, 0},
		6: {0, -1, h, 1, 0, 0},
		7: {0, -1, h, -1, 0, w},
		8: {0, 1, 0, -1, 0, w},
	}
	if orientation >= 5 {
		b = image.Rect(0, 0, b.Dy(), b.Dx())
	}
	dst := image.NewRGBA(b)
	draw.NearestNeighbor.Transform(dst, matrix[orientation], img, img.Bounds(), draw.Src, nil)
	return dst
}
