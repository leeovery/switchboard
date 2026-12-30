package theme

import (
	"image/color"
	"math"
)

// WCAG's least for large text and marks.
const leastContrast = 3

const lightnessStep = 0.005

// readable moves c's lightness away from on's till it reads there, keeping its hue, and its chroma
// as far as sRGB holds it.
func readable(c, on color.Color) color.Color {
	step, darker := lightnessStep, luminance(c) < luminance(on)
	if darker && contrast(color.Black, on) >= leastContrast || contrast(color.White, on) < leastContrast {
		step = -step
	}
	r, g, b, _ := c.RGBA()
	l, a, bb := toOKLab(linear(r), linear(g), linear(b))
	chroma, angle := math.Hypot(a, bb), math.Atan2(bb, a)
	for contrast(c, on) < leastContrast {
		l += step
		c = inSRGB(l, chroma, angle)
	}
	return c
}

func contrast(a, b color.Color) float64 {
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

func luminance(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}
