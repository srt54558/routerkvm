//go:build routerkvm_passthrough

package vnc

import (
	"errors"
	"image"
)

// RouterKVM accepts only prevalidated, size-tagged JPEG frame buffers.
// Do not link a pixel codec or synthesize missing frames on the router.
var errPixelsUnavailable = errors.New("RouterKVM requires native Tight JPEG frames")

func jpegConfig([]byte) (image.Config, error)  { return image.Config{}, errPixelsUnavailable }
func decodeFrame([]byte) (*image.YCbCr, error) { return nil, errPixelsUnavailable }
func placeholderJPEG(int, int) ([]byte, error) { return nil, errPixelsUnavailable }
