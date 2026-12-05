package mascot

import (
	_ "embed"
	"encoding/json"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"

	"golang.org/x/image/vector"
)

//go:embed native_presets.json
var nativePresetsJSON []byte

type nativeCoat struct {
	ID, Name, Pattern, Fur, Patch, PatchA, PatchB, Tail, Line, Eye, Eye2, Whisker, WhiskerOut, Stripe, Inner, Lid, Shut, Leg, Mask, Ear string
	Spots                                                                                                                               []CatSpot
}
type nativeKey struct {
	Code, Label         string
	X, Y, Width, Height float64
	Accent              string
}
type nativeLayout struct {
	Units, Rows float64
	Keys        []nativeKey
}

var nativePresets = func() struct {
	Coats   []nativeCoat
	Layouts map[string]nativeLayout
} {
	var presets struct {
		Coats   []nativeCoat
		Layouts map[string]nativeLayout
	}
	if err := json.Unmarshal(nativePresetsJSON, &presets); err != nil {
		panic(err)
	}
	return presets
}()

func hexColor(s string) color.NRGBA {
	n, _ := strconv.ParseUint(strings.TrimPrefix(s, "#"), 16, 32)
	return color.NRGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 255}
}
func blendColor(a, b color.NRGBA, t float64) color.NRGBA {
	return color.NRGBA{uint8(math.Round(mix(float64(a.R), float64(b.R), t))), uint8(math.Round(mix(float64(a.G), float64(b.G), t))), uint8(math.Round(mix(float64(a.B), float64(b.B), t))), 255}
}
func colorHex(c color.NRGBA) string {
	const digits = "0123456789abcdef"
	return string([]byte{'#', digits[c.R>>4], digits[c.R&15], digits[c.G>>4], digits[c.G&15], digits[c.B>>4], digits[c.B&15]})
}
func coatLuma(s string) float64 {
	c := hexColor(s)
	return (.2126*float64(c.R) + .7152*float64(c.G) + .0722*float64(c.B)) / 255
}

func resolveNativeCoat(id string, cats []CustomCat) nativeCoat {
	for _, c := range nativePresets.Coats {
		if c.ID == id {
			return c
		}
	}
	for _, c := range cats {
		if "custom:"+c.ID == id || c.ID == id {
			fur := hexColor(c.Fur)
			lum := coatLuma(c.Fur)
			line := blendColor(fur, hexColor("#1c1a16"), .5)
			if lum < .2 {
				line = blendColor(fur, hexColor("#b5b1a2"), .6)
			} else if lum > .8 {
				line = blendColor(fur, hexColor("#8a8676"), .75)
			}
			whisker := "#f4f4ee"
			if lum > .7 {
				whisker = "#b5b1a2"
			}
			innerMix := .45
			if lum > .78 {
				innerMix = .65
			}
			coat := nativeCoat{ID: id, Pattern: c.Pattern, Fur: c.Fur, Patch: c.Patch, Line: colorHex(line), Eye: c.Eye, Eye2: c.Eye2, Whisker: whisker, WhiskerOut: colorHex(line), Stripe: colorHex(blendColor(fur, hexColor("#1c1a16"), .28)), Inner: colorHex(blendColor(fur, hexColor("#f2b9b0"), innerMix)), Spots: c.Spots}
			if c.Pattern == "solid" {
				coat.Patch, coat.Stripe = c.Fur, c.Fur
			}
			if c.Pattern == "calico" {
				coat.Patch, coat.PatchA, coat.PatchB, coat.Tail, coat.Stripe = c.Fur, c.Patch, c.Accent, c.Accent, c.Fur
			}
			return coat
		}
	}
	return nativePresets.Coats[0]
}

// buildNativeTexture reproduces the upstream procedural UV markings. Head and
// body share one small atlas; changing a coat never rebuilds the animation.
func buildNativeTexture(c nativeCoat) *image.NRGBA {
	const size = 256
	img := image.NewNRGBA(image.Rect(0, 0, size*2, size))
	base := hexColor(c.Fur)
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = base.R, base.G, base.B, 255
	}
	paint := func(head bool, tint string, alpha float64, points [][2]float64) {
		offset := 0
		if head {
			offset = size
		}
		for _, wrap := range []float64{-1, 0, 1} {
			r := vector.NewRasterizer(size, size)
			for i, p := range points {
				x, y := float32((p[0]+wrap)*size), float32((1-p[1])*size)
				if i == 0 {
					r.MoveTo(x, y)
				} else {
					r.LineTo(x, y)
				}
			}
			r.ClosePath()
			col := hexColor(tint)
			col.A = uint8(clamp(alpha, 0, 1) * 255)
			sub := img.SubImage(image.Rect(offset, 0, offset+size, size)).(*image.NRGBA)
			// Rasterizer coordinates are local; draw into a zero-origin view.
			view := &image.NRGBA{Pix: sub.Pix, Stride: sub.Stride, Rect: image.Rect(0, 0, size, size)}
			r.Draw(view, view.Bounds(), &image.Uniform{C: col}, image.Point{})
		}
	}
	lump := func(head bool, u, v, rx, ry float64, tint string, rot, wob, phase, alpha float64) {
		points := make([][2]float64, 49)
		for i := range points {
			t := float64(i) / 48 * 2 * math.Pi
			k := 1 + wob*(math.Sin(t*3+phase)*.7+math.Sin(t*5+phase*1.7)*.3)
			x, y := math.Cos(t)*rx*k, math.Sin(t)*ry*k
			points[i] = [2]float64{u + x*math.Cos(rot) - y*math.Sin(rot), v - x*math.Sin(rot) - y*math.Cos(rot)}
		}
		paint(head, tint, alpha, points)
	}
	leaf := func(head bool, u0, v0, u1, v1, th float64) {
		dx, dy := u1-u0, v1-v0
		n := math.Hypot(dx, dy)
		nx, ny := -dy/n*th, dx/n*th
		points := make([][2]float64, 0, 34)
		for side := 0; side < 2; side++ {
			for j := 0; j <= 16; j++ {
				t := float64(j) / 16
				k := 1.
				if side == 1 {
					t = 1 - t
					k = -.9
				}
				points = append(points, [2]float64{mix(u0, u1, t) + 2*(1-t)*t*nx*k, mix(v0, v1, t) + 2*(1-t)*t*ny*k})
			}
		}
		paint(head, c.Stripe, 1, points)
	}
	if strings.Contains(c.Pattern, "tabby") {
		for _, mark := range [][3]float64{{.2, .17, .05}, {.285, .1, .03}, {.37, .19, .06}, {.455, .12, .035}, {.54, .16, .05}, {.62, .09, .03}} {
			v, l, d := mark[0], mark[1], mark[2]
			leaf(false, .86, v+.02, .86+l+.12, v-d, .02)
			leaf(false, .64, v+.02, .64-l-.12, v-d, .02)
		}
		leaf(false, .75, .12, .75, .7, .02)
		leaf(true, .75, .35, .75, .85, .022)
		leaf(true, .68, .45, .62, .72, .016)
		leaf(true, .82, .45, .88, .72, .016)
	}
	if strings.Contains(c.Pattern, "calico") {
		lump(false, .04, .42, .15, .2, c.PatchA, .2, .12, .6, 1)
		lump(false, .56, .22, .13, .13, c.PatchB, 0, .14, 2.1, 1)
		lump(false, .78, .5, .16, .22, c.PatchB, 0, .12, 4.2, 1)
		lump(false, .5, .56, .1, .12, c.PatchA, 0, .14, 1.3, 1)
		lump(true, .10, .70, .14, .28, c.PatchA, .3, .12, .7, 1)
		lump(true, .41, .73, .12, .26, c.PatchB, -.3, .12, 3.4, 1)
		lump(true, .75, .55, .24, .36, c.PatchB, 0, .1, 5.1, 1)
		lump(true, .5, .97, .62, .22, c.PatchB, 0, .05, 4.4, 1)
		lump(true, .06, .93, .3, .26, c.PatchA, 0, .12, .3, 1)
		lump(true, .97, .48, .11, .2, c.PatchA, 0, .12, 2.6, 1)
	}
	if c.Mask != "" {
		col := hexColor(c.Mask)
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				d := math.Hypot((float64(x)/size-.25)/.18, (float64(y)/size-.533)/.238)
				if d < 1 {
					at := img.NRGBAAt(x+size, y)
					img.SetNRGBA(x+size, y, blendColor(at, col, 1-smooth(.65, 1, d)))
				}
			}
		}
	}
	for _, s := range c.Spots {
		lump(s.Part == "head", s.X, s.Y, s.RX, s.RY, s.Color, s.Rotation*math.Pi/180, 0, 0, s.Opacity)
	}
	return img
}
