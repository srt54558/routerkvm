//go:build !routerkvm_passthrough

package vnc

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
)

func jpegConfig(data []byte) (image.Config, error) { return jpeg.DecodeConfig(bytes.NewReader(data)) }

func decodeFrame(data []byte) (*image.YCbCr, error) {
	decoded, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	frame, ok := decoded.(*image.YCbCr)
	if !ok {
		return nil, errors.New("JPEG is not a YCbCr image")
	}
	return frame, nil
}
