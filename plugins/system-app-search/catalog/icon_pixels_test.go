package catalog

import (
	"bytes"
	"image/color"
	"testing"
)

func TestPlatformWindowsIconPixels(t *testing.T) {
	black := make([]byte, applicationIconSize*applicationIconSize*4)
	white := bytes.Repeat([]byte{255}, len(black))
	// Transparent, opaque red, and half-transparent red. DIB alpha is
	// intentionally zero: legacy icon rendering does not supply usable alpha.
	copy(black[4:], []byte{0, 0, 255, 0, 0, 0, 128, 0})
	copy(white[4:], []byte{0, 0, 255, 0, 127, 127, 255, 0})
	img := windowsIconPixels(black, white)
	for x, want := range []color.NRGBA{{}, {R: 255, A: 255}, {R: 255, A: 128}} {
		if got := img.NRGBAAt(x, 0); got != want {
			t.Fatalf("pixel %d: got %v, want %v", x, got, want)
		}
	}
}

func TestPlatformWindowsBitmapPixels(t *testing.T) {
	if windowsBitmapPixels(nil, 0, 0) != nil || windowsBitmapPixels(make([]byte, 16), 2, 2) != nil {
		t.Fatal("empty or all-zero bitmap must return nil")
	}
	// 128x64 premultiplied BGRA bitmap: left half semi-transparent red, right half opaque green.
	srcW, srcH := 128, 64
	bgra := make([]byte, srcW*srcH*4)
	for y := 0; y < srcH; y++ {
		for x := 0; x < srcW; x++ {
			idx := (y*srcW + x) * 4
			if x < srcW/2 {
				// Premultiplied (R=255, A=128) -> stored R=128, A=128.
				bgra[idx+2], bgra[idx+3] = 128, 128
			} else {
				bgra[idx+1], bgra[idx+3] = 255, 255
			}
		}
	}
	img := windowsBitmapPixels(bgra, srcW, srcH)
	if img == nil || img.Bounds().Dx() != applicationIconSize || img.Bounds().Dy() != applicationIconSize {
		t.Fatalf("unexpected bitmap bounds: %v", img)
	}
	// 128x64 scales to 64x32 centered vertically at y=[16, 48).
	if got := img.NRGBAAt(10, 0); got.A != 0 {
		t.Fatalf("top letterbox pixel should be transparent: %v", got)
	}
	if got := img.NRGBAAt(10, 32); got.R < 250 || got.G != 0 || got.A != 128 {
		t.Fatalf("left un-premultiplied red pixel mismatch: %v", got)
	}
	if got := img.NRGBAAt(50, 32); got != (color.NRGBA{G: 255, A: 255}) {
		t.Fatalf("right opaque green pixel mismatch: %v", got)
	}

	// Legacy 32-bit DIB with zero alpha channel falls back to opaque.
	opaque := make([]byte, 4*4*4)
	for i := 0; i < len(opaque); i += 4 {
		opaque[i] = 200 // Blue channel only, alpha=0.
	}
	legacy := windowsBitmapPixels(opaque, 4, 4)
	if legacy == nil || legacy.NRGBAAt(32, 32) != (color.NRGBA{B: 200, A: 255}) {
		t.Fatalf("zero-alpha legacy bitmap fallback failed: %v", legacy)
	}
}
