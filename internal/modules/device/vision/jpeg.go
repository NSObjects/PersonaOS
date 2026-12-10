package vision

import (
	"bytes"
	"image/jpeg"
)

// validateJPEG bounds allocation before decoding and verifies that the image
// has complete JPEG markers and decodes successfully. No conversion, disk
// writes or image content logging occurs on this path.
func validateJPEG(data []byte) (int, int, error) {
	if len(data) > MaxFrameBytes {
		return 0, 0, ErrFrameTooLarge
	}
	if len(data) < 4 || !bytes.HasPrefix(data, []byte{0xff, 0xd8}) ||
		!bytes.HasSuffix(data, []byte{0xff, 0xd9}) {
		return 0, 0, ErrInvalidJPEG
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || !validDimensions(config.Width, config.Height) {
		return 0, 0, ErrInvalidJPEG
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx() != config.Width || img.Bounds().Dy() != config.Height {
		return 0, 0, ErrInvalidJPEG
	}
	return config.Width, config.Height, nil
}

func validDimensions(width, height int) bool {
	return width > 0 && height > 0 &&
		((width <= MaxWidth && height <= MaxHeight) || (width <= MaxHeight && height <= MaxWidth))
}
