//go:build !darwin || !cgo || ios

package filescan

import (
	"context"
	"image"
)

func decodeHEIF(context.Context, []byte) (image.Image, error) {
	return nil, ErrUnsupportedImage
}
