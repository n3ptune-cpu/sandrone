package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func testPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestInspectImage(t *testing.T) {
	data := testPNG(t, 12, 8)
	info, ok, err := inspectImage(data)
	if err != nil || !ok || info.MediaType != "image/png" || info.Extension != ".png" || info.Width != 12 || info.Height != 8 {
		t.Fatalf("info=%+v image=%t err=%v", info, ok, err)
	}
	if _, ok, err := inspectImage([]byte("plain text attachment")); err != nil || ok {
		t.Fatalf("text file classified as image: image=%t err=%v", ok, err)
	}
}

func TestInspectImageRejectsMalformedAndOversized(t *testing.T) {
	valid := testPNG(t, 8, 8)
	if _, ok, err := inspectImage(valid[:24]); !ok || err == nil {
		t.Fatalf("truncated PNG accepted: image=%t err=%v", ok, err)
	}
	if _, ok, err := inspectImage(testPNG(t, maxImageDimension+1, 1)); !ok || err == nil {
		t.Fatalf("oversized dimensions accepted: image=%t err=%v", ok, err)
	}
	webp := []byte("RIFF\x00\x00\x00\x00WEBP")
	if _, ok, err := inspectImage(webp); !ok || err == nil || !strings.Contains(err.Error(), "WebP") {
		t.Fatalf("unsupported WebP did not fail clearly: image=%t err=%v", ok, err)
	}
}
