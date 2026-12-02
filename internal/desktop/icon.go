package desktop

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/png"
	"math"
)

// RenderTrayIcons decodes a PNG icon and produces two 32x32 RGBA images:
// the base icon and a copy with an unread badge dot in the top-right corner.
func RenderTrayIcons(pngData []byte) (normal *image.RGBA, unread *image.RGBA, err error) {
	src, _, err := image.Decode(bytes.NewReader(pngData))
	if err != nil {
		return nil, nil, fmt.Errorf("decode tray png: %w", err)
	}

	const size = 32
	normal = resizeRGBA(src, size, size)
	unread = cloneRGBA(normal)
	drawUnreadBadge(unread)
	return normal, unread, nil
}

func resizeRGBA(src image.Image, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	if srcW <= 0 || srcH <= 0 {
		return dst
	}

	// Area-averaged box downscale for crisp tray icons.
	for y := 0; y < dstH; y++ {
		y0 := sb.Min.Y + (y*srcH)/dstH
		y1 := sb.Min.Y + ((y+1)*srcH)/dstH
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < dstW; x++ {
			x0 := sb.Min.X + (x*srcW)/dstW
			x1 := sb.Min.X + ((x+1)*srcW)/dstW
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var rSum, gSum, bSum, aSum, count uint64
			for sy := y0; sy < y1 && sy < sb.Max.Y; sy++ {
				for sx := x0; sx < x1 && sx < sb.Max.X; sx++ {
					r, g, b, a := src.At(sx, sy).RGBA()
					rSum += uint64(r >> 8)
					gSum += uint64(g >> 8)
					bSum += uint64(b >> 8)
					aSum += uint64(a >> 8)
					count++
				}
			}
			if count > 0 {
				dst.SetRGBA(x, y, color.RGBA{
					R: uint8(rSum / count),
					G: uint8(gSum / count),
					B: uint8(bSum / count),
					A: uint8(aSum / count),
				})
			}
		}
	}
	return dst
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

// drawUnreadBadge overlays a high-contrast badge dot in the top-right corner.
func drawUnreadBadge(img *image.RGBA) {
	b := img.Bounds()
	cx := float64(b.Max.X) - 7.5
	cy := float64(b.Min.Y) + 7.5
	outerR := 6.8
	innerR := 5.2

	borderCol := color.RGBA{R: 17, G: 27, B: 33, A: 255}
	fillCol := color.RGBA{R: 255, G: 69, B: 58, A: 255}

	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			dx := (float64(x) + 0.5) - cx
			dy := (float64(y) + 0.5) - cy
			dist := math.Hypot(dx, dy)
			if dist <= innerR {
				img.SetRGBA(x, y, fillCol)
			} else if dist <= outerR {
				img.SetRGBA(x, y, borderCol)
			}
		}
	}
}
