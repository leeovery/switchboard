package theme

import (
	"image/color"
	"math"
	"testing"
)

func TestReadableMovesAColourOnlyInLightness(t *testing.T) {
	tests := []struct {
		name       string
		colour, on color.RGBA
		lightened  bool
	}{
		{name: "a red on a mid slate", colour: color.RGBA{R: 0xBF, G: 0x61, B: 0x6A, A: 0xff}, on: color.RGBA{R: 0x43, G: 0x4C, B: 0x5E, A: 0xff}, lightened: true},
		{name: "a dark red on a dark ground", colour: color.RGBA{R: 0x50, G: 0x10, B: 0x10, A: 0xff}, on: color.RGBA{R: 0x20, G: 0x20, B: 0x28, A: 0xff}, lightened: true},
		{name: "an orange on a pale lilac", colour: color.RGBA{R: 0xE0, G: 0x90, B: 0x40, A: 0xff}, on: color.RGBA{R: 0xD5, G: 0xD0, B: 0xEA, A: 0xff}},
		{name: "a pale yellow, lighter than its pale ground", colour: color.RGBA{R: 0xF8, G: 0xF0, B: 0xB0, A: 0xff}, on: color.RGBA{R: 0xD5, G: 0xD0, B: 0xEA, A: 0xff}},
		{name: "a red darker than a ground black can't be read on", colour: color.RGBA{R: 0x40, A: 0xff}, on: color.RGBA{R: 0x38, G: 0x38, B: 0x40, A: 0xff}, lightened: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if ratio := contrast(tt.colour, tt.on); ratio >= leastContrast {
				t.Fatalf("the colour contrasts %.2f to 1 as it is, want one that doesn't read", ratio)
			}
			got := readable(tt.colour, tt.on)
			if ratio := contrast(got, tt.on); ratio < leastContrast || ratio > leastContrast+0.2 {
				t.Errorf("readable gives %v, %.2f to 1, want it no further than it need go past %d", got, ratio, leastContrast)
			}
			wasL, wasA, wasB := OKLab(tt.colour)
			gotL, gotA, gotB := OKLab(got)
			if gotL > wasL != tt.lightened {
				t.Errorf("its lightness goes from %.2f to %.2f, want it lightened: %t", wasL, gotL, tt.lightened)
			}
			if turned := math.Abs(math.Remainder(math.Atan2(gotB, gotA)-math.Atan2(wasB, wasA), 2*math.Pi)); turned > 0.05 {
				t.Errorf("its hue turns %.2f radians, want it kept", turned)
			}
		})
	}
}

func TestReadableReadsOnEveryGround(t *testing.T) {
	channels := []uint8{0, 0x40, 0x80, 0xc0, 0xff}
	var colours []color.RGBA
	for _, r := range channels {
		for _, g := range channels {
			for _, b := range channels {
				colours = append(colours, color.RGBA{R: r, G: g, B: b, A: 0xff})
			}
		}
	}
	for _, on := range colours {
		for _, c := range colours {
			if ratio := contrast(readable(c, on), on); ratio < leastContrast {
				t.Errorf("readable(%v, %v) contrasts %.2f to 1, want %d at least", c, on, ratio, leastContrast)
			}
		}
	}
}
