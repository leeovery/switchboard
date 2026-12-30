package theme

import "image/color"

func OKLab(c color.Color) (l, a, b float64) {
	r, g, bl, _ := c.RGBA()
	return toOKLab(linear(r), linear(g), linear(bl))
}
