package main

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"strings"
)

const (
	maxImageDimension = 8192
	maxImagePixels    = 32 * 1024 * 1024
)

type imageInput struct {
	MediaType string
	Extension string
	Width     int
	Height    int
}

// inspectImage uses the file signature, not its name, to identify supported
// image inputs. SVG and unknown formats remain opaque file attachments.
func inspectImage(data []byte) (imageInput, bool, error) {
	if len(data) == 0 || len(data) > maxInputBytes {
		return imageInput{}, false, errors.New("image is empty or exceeds the 8 MiB upload limit")
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return imageInput{}, true, errors.New("WebP image input is not supported; use JPEG, PNG or GIF")
	}
	mediaType := http.DetectContentType(data)
	ext := ""
	switch mediaType {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	case "image/gif":
		ext = ".gif"
	case "image/webp":
		return imageInput{}, true, errors.New("WebP image input is not supported; use JPEG, PNG or GIF")
	default:
		if strings.HasPrefix(mediaType, "image/") {
			return imageInput{}, true, errors.New("unsupported image format; use JPEG, PNG or GIF")
		}
		return imageInput{}, false, nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return imageInput{}, true, errors.New("image data could not be decoded")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxImageDimension || cfg.Height > maxImageDimension ||
		cfg.Width > maxImagePixels/cfg.Height {
		return imageInput{}, true, errors.New("image dimensions exceed the supported 8192-pixel side or 32-megapixel limit")
	}
	return imageInput{MediaType: mediaType, Extension: ext, Width: cfg.Width, Height: cfg.Height}, true, nil
}
