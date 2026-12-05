package mascot

import (
	"math"
	"testing"
)

func TestFollowPositionCornersOffsetsAndScreenEdges(t *testing.T) {
	settings := DefaultSettings()
	settings.FollowDistance = 12
	candidate := PlacementRect{500, 400, 300, 160}
	work := PlacementRect{0, 0, 1920, 1080}
	for _, test := range []struct {
		corner string
		x, y   int
	}{{"top-left", 288, 238}, {"top-right", 812, 238}, {"bottom-left", 288, 572}, {"bottom-right", 812, 572}} {
		settings.FollowCorner = test.corner
		x, y := FollowPosition(candidate, work, 200, 150, settings, 1)
		if x != test.x || y != test.y {
			t.Errorf("%s: %d,%d", test.corner, x, y)
		}
	}
	settings.FollowOffsetX, settings.FollowOffsetY = 10, 20
	x, y := FollowPosition(candidate, work, 200, 150, settings, 1.5)
	if x != 833 || y != 608 {
		t.Fatalf("DPI offsets: %d,%d", x, y)
	}
	candidate = PlacementRect{1800, 940, 120, 140}
	x, y = FollowPosition(candidate, work, 200, 150, settings, 1)
	if x != 1720 || y != 930 {
		t.Fatalf("screen clamp must allow overlap: %d,%d", x, y)
	}
}

func TestDefaultFollowPositionOverlapsCandidateTail(t *testing.T) {
	settings := DefaultSettings()
	if settings.FollowCorner != "tail" || settings.FollowDistance != 0 {
		t.Fatalf("default placement must be the candidate tail: %+v", settings)
	}
	for _, dpi := range []float64{1, 1.5, 2} {
		candidate := PlacementRect{500, 800, 380, 74}
		work := PlacementRect{0, 0, 3840, 2160}
		padding := int(math.Round(float64(OutlinePadding(settings.OutlineWidth)) * dpi))
		width, height := int(396*dpi)+2*padding, int(288*dpi)+2*padding
		x, y := FollowPosition(candidate, work, width, height, settings, dpi)
		visibleLeft := x + padding + int(math.Round(108*dpi))
		visibleRight := x + padding + int(math.Round(293*dpi))
		visibleBottom := y + padding + int(math.Round(243*dpi))
		protrusion := visibleRight - candidate.X - candidate.Width
		overlap := visibleBottom - candidate.Y
		if visibleLeft >= candidate.X+candidate.Width || protrusion < int(35*dpi) || protrusion > int(55*dpi) || overlap < int(6*dpi) || overlap > int(18*dpi) {
			t.Fatalf("dpi %v: tail placement mismatch: left=%d protrusion=%d overlap=%d", dpi, visibleLeft, protrusion, overlap)
		}
		settings.FollowDistance = 24
		gapX, gapY := FollowPosition(candidate, work, width, height, settings, dpi)
		if gapX-x != int(24*dpi) || y-gapY != int(24*dpi) {
			t.Errorf("dpi %v: initial gap must move away from candidate", dpi)
		}
		settings.FollowDistance = 0
	}
}

func TestTailOutlinePaddingKeepsCharacterPosition(t *testing.T) {
	for _, dpi := range []float64{1, 1.5, 2} {
		for _, layout := range []string{"65", "98", "104"} {
			settings := DefaultSettings()
			settings.KeyboardLayout = layout
			settings.OutlineWidth = 0
			width, height := WindowDimensions(layout, settings.Scale)
			width, height = int(math.Round(float64(width)*dpi)), int(math.Round(float64(height)*dpi))
			candidate, work := PlacementRect{800, 800, 380, 74}, PlacementRect{0, 0, 3840, 2160}
			x, y := FollowPosition(candidate, work, width, height, settings, dpi)
			for _, outline := range []float64{1, 3.1, 6} {
				settings.OutlineWidth = outline
				padding := int(math.Round(float64(OutlinePadding(outline)) * dpi))
				paddedX, paddedY := FollowPosition(candidate, work, width+2*padding, height+2*padding, settings, dpi)
				if paddedX+padding != x || paddedY+padding != y {
					t.Errorf("layout %s dpi %v outline %v moved the character", layout, dpi, outline)
				}
			}
		}
	}
}
