package catalog

import "image"

const applicationIconSize = 64

// windowsIconPixels reconstructs straight RGBA from two offscreen BGRA renders.
// Kept independent of Win32 so transparency conversion is tested on every OS.
func windowsIconPixels(black, white []byte) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, applicationIconSize, applicationIconSize))
	for i := 0; i < len(img.Pix); i += 4 {
		alpha := 255 - max(0, int(white[i])-int(black[i]), int(white[i+1])-int(black[i+1]), int(white[i+2])-int(black[i+2]))
		if alpha == 0 {
			continue
		}
		for channel := 0; channel < 3; channel++ {
			img.Pix[i+channel] = byte(min(255, (int(black[i+2-channel])*255+alpha/2)/alpha))
		}
		img.Pix[i+3] = byte(alpha)
	}
	return img
}

// windowsBitmapPixels converts a top-down 32-bit BGRA bitmap (such as one from
// IShellItemImageFactory) into a 64x64 straight-RGBA image. Premultiplied alpha
// is un-premultiplied; legacy bitmaps whose alpha channel is entirely zero are
// treated as opaque when non-black pixels are present.
func windowsBitmapPixels(bgra []byte, srcW, srcH int) *image.NRGBA {
	if srcW <= 0 || srcH <= 0 || len(bgra) < srcW*srcH*4 {
		return nil
	}
	hasAlpha := false
	hasColor := false
	for i := 0; i < srcW*srcH*4; i += 4 {
		if bgra[i+3] != 0 {
			hasAlpha = true
			break
		}
		if bgra[i] != 0 || bgra[i+1] != 0 || bgra[i+2] != 0 {
			hasColor = true
		}
	}
	if !hasAlpha && !hasColor {
		return nil
	}
	opaqueFallback := !hasAlpha
	dst := image.NewNRGBA(image.Rect(0, 0, applicationIconSize, applicationIconSize))
	// Fit proportionally into 64x64 without distorting non-square tiles.
	dstW, dstH := applicationIconSize, applicationIconSize
	if srcW > srcH {
		dstH = max(1, (srcH*applicationIconSize+srcW/2)/srcW)
	} else if srcH > srcW {
		dstW = max(1, (srcW*applicationIconSize+srcH/2)/srcH)
	}
	offX := (applicationIconSize - dstW) / 2
	offY := (applicationIconSize - dstH) / 2
	for y := 0; y < dstH; y++ {
		y0 := (y * srcH) / dstH
		y1 := ((y + 1) * srcH) / dstH
		if y1 <= y0 {
			y1 = min(srcH, y0+1)
		}
		for x := 0; x < dstW; x++ {
			x0 := (x * srcW) / dstW
			x1 := ((x + 1) * srcW) / dstW
			if x1 <= x0 {
				x1 = min(srcW, x0+1)
			}
			var sumR, sumG, sumB, sumA, count int
			for sy := y0; sy < y1; sy++ {
				row := sy * srcW * 4
				for sx := x0; sx < x1; sx++ {
					idx := row + sx*4
					b, g, r, a := int(bgra[idx]), int(bgra[idx+1]), int(bgra[idx+2]), int(bgra[idx+3])
					if opaqueFallback {
						a = 255
					}
					sumR += r
					sumG += g
					sumB += b
					sumA += a
					count++
				}
			}
			if count == 0 {
				continue
			}
			a := (sumA + count/2) / count
			if a == 0 {
				continue
			}
			out := ((offY+y)*applicationIconSize + (offX + x)) * 4
			if opaqueFallback {
				dst.Pix[out] = byte(min(255, (sumR+count/2)/count))
				dst.Pix[out+1] = byte(min(255, (sumG+count/2)/count))
				dst.Pix[out+2] = byte(min(255, (sumB+count/2)/count))
				dst.Pix[out+3] = 255
				continue
			}
			// Source premultiplied BGRA channels averaged over the box, then un-premultiplied.
			dst.Pix[out] = byte(min(255, (sumR*255+sumA/2)/sumA))
			dst.Pix[out+1] = byte(min(255, (sumG*255+sumA/2)/sumA))
			dst.Pix[out+2] = byte(min(255, (sumB*255+sumA/2)/sumA))
			dst.Pix[out+3] = byte(min(255, a))
		}
	}
	return dst
}
