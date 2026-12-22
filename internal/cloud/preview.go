package cloud

import (
	"bytes"
	"errors"
	"image/jpeg"
	"io"
)

// ReadJPEG limits encoded bytes before allocating a decoded preview.
func ReadJPEG(r io.Reader, maxBytes, maxPixels int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil || int64(len(data)) > maxBytes {
		return nil, errors.New("interrupted or oversized preview")
	}
	if err := ValidateJPEG(data, maxPixels); err != nil {
		return nil, err
	}
	return data, nil
}

// ValidateJPEG checks dimensions and rejects truncated images before caching.
func ValidateJPEG(data []byte, maxPixels int64) error {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return errors.New("invalid JPEG preview")
	}
	if _, err = jpeg.Decode(bytes.NewReader(data)); err != nil {
		return errors.New("incomplete JPEG preview")
	}
	return nil
}
