package mascot

import (
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"sort"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// PhotoPalette holds the dominant coat colors and inferred pattern extracted from a local photo.
type PhotoPalette struct {
	Fur     string
	Patch   string
	Accent  string
	Pattern string
}

// ExtractColorsFromPhoto decodes a local PNG/JPEG/WebP photo and runs 7paws's local-only
// k-means palette extraction. No image data ever leaves the machine.
func ExtractColorsFromPhoto(path string) (PhotoPalette, error) {
	file, err := os.Open(path)
	if err != nil {
		return PhotoPalette{}, fmt.Errorf("无法打开图片：%w", err)
	}
	defer file.Close()
	config, _, err := image.DecodeConfig(file)
	if err != nil || config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 40_000_000 {
		return PhotoPalette{}, fmt.Errorf("图片无法读取或超过 4000 万像素；请缩小后重试")
	}
	if _, err := file.Seek(0, 0); err != nil {
		return PhotoPalette{}, err
	}

	src, _, err := image.Decode(file)
	if err != nil {
		return PhotoPalette{}, fmt.Errorf("无法解析图片（支持 PNG、JPEG、WebP）：%w", err)
	}
	return ExtractColorsFromImage(src)
}

// ExtractColorsFromImage runs 7paws's 4-center k-means palette extraction on an already decoded image.
func ExtractColorsFromImage(src image.Image) (PhotoPalette, error) {
	bounds := src.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return PhotoPalette{}, fmt.Errorf("图片尺寸无效")
	}

	const width = 96
	height := int(math.Round(float64(srcH) / float64(srcW) * width))
	if height < 16 {
		height = 16
	}
	height = min(height, 192)
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)

	samples := make([][3]float64, 0, width*height)
	yStart := int(math.Floor(float64(height) * 0.08))
	yEnd := int(math.Ceil(float64(height) * 0.92))
	xStart := int(math.Floor(float64(width) * 0.08))
	xEnd := int(math.Ceil(float64(width) * 0.92))
	for y := yStart; y < yEnd && y < height; y++ {
		for x := xStart; x < xEnd && x < width; x++ {
			off := dst.PixOffset(x, y)
			if dst.Pix[off+3] < 200 {
				continue
			}
			samples = append(samples, [3]float64{
				float64(dst.Pix[off]),
				float64(dst.Pix[off+1]),
				float64(dst.Pix[off+2]),
			})
		}
	}
	if len(samples) < 32 {
		return PhotoPalette{}, fmt.Errorf("图片可用像素不足")
	}

	seeds := [4]float64{0.12, 0.4, 0.68, 0.9}
	var centers [4][3]float64
	for i, f := range seeds {
		idx := int(math.Floor(f * float64(len(samples)-1)))
		centers[i] = samples[idx]
	}

	var counts [4]int
	for iter := 0; iter < 12; iter++ {
		var sums [4][3]float64
		counts = [4]int{}
		for _, sample := range samples {
			best := 0
			bestDist := math.Inf(1)
			for k := 0; k < 4; k++ {
				dr := sample[0] - centers[k][0]
				dg := sample[1] - centers[k][1]
				db := sample[2] - centers[k][2]
				dist := dr*dr + dg*dg + db*db
				if dist < bestDist {
					bestDist = dist
					best = k
				}
			}
			counts[best]++
			sums[best][0] += sample[0]
			sums[best][1] += sample[1]
			sums[best][2] += sample[2]
		}
		for k := 0; k < 4; k++ {
			if counts[k] > 0 {
				inv := 1.0 / float64(counts[k])
				centers[k] = [3]float64{sums[k][0] * inv, sums[k][1] * inv, sums[k][2] * inv}
			}
		}
	}

	type cluster struct {
		color [3]float64
		count int
	}
	ranked := make([]cluster, 4)
	for k := 0; k < 4; k++ {
		ranked[k] = cluster{color: centers[k], count: counts[k]}
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].count > ranked[j].count })

	dist := func(a, b [3]float64) float64 {
		dr, dg, db := a[0]-b[0], a[1]-b[1], a[2]-b[2]
		return math.Sqrt(dr*dr + dg*dg + db*db)
	}

	fur := ranked[0].color
	var patch *[3]float64
	var accent *[3]float64
	for i := 1; i < len(ranked); i++ {
		if ranked[i].count == 0 {
			continue
		}
		c := ranked[i].color
		if patch == nil && dist(c, fur) > 60 {
			cp := c
			patch = &cp
			continue
		}
		if accent == nil && dist(c, fur) > 60 && (patch == nil || dist(c, *patch) > 60) {
			ca := c
			accent = &ca
		}
	}

	pattern := "solid"
	patchCol := fur
	accentCol := fur
	if patch != nil {
		pattern = "bicolor"
		patchCol = *patch
		accentCol = *patch
	}
	if accent != nil {
		pattern = "calico"
		accentCol = *accent
	}
	return PhotoPalette{
		Fur:     rgbHex(fur),
		Patch:   rgbHex(patchCol),
		Accent:  rgbHex(accentCol),
		Pattern: pattern,
	}, nil
}

func rgbHex(c [3]float64) string {
	clampByte := func(v float64) int {
		n := int(math.Round(v))
		if n < 0 {
			return 0
		}
		if n > 255 {
			return 255
		}
		return n
	}
	return fmt.Sprintf("#%02x%02x%02x", clampByte(c[0]), clampByte(c[1]), clampByte(c[2]))
}
