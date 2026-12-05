package mascot

import "math"

type PlacementRect struct{ X, Y, Width, Height int }

const (
	tailAnchorX = 0.625
	tailAnchorY = 0.8
)

func FollowPosition(candidate, work PlacementRect, width, height int, settings Settings, dpi float64) (int, int) {
	gap := int(float64(settings.FollowDistance) * dpi)
	x, y := candidate.X-width-gap, candidate.Y-height-gap
	if settings.FollowCorner == "top-right" || settings.FollowCorner == "bottom-right" {
		x = candidate.X + candidate.Width + gap
	}
	if settings.FollowCorner == "bottom-left" || settings.FollowCorner == "bottom-right" {
		y = candidate.Y + candidate.Height + gap
	}
	if settings.FollowCorner == "tail" {
		padding := int(math.Round(float64(OutlinePadding(settings.OutlineWidth)) * dpi))
		x = candidate.X + candidate.Width - int(math.Round(float64(width-2*padding)*tailAnchorX)) - padding + gap
		y = candidate.Y - int(math.Round(float64(height-2*padding)*tailAnchorY)) - padding - gap
	}
	x = clampInt(x, work.X, max(work.X, work.X+work.Width-width))
	y = clampInt(y, work.Y, max(work.Y, work.Y+work.Height-height))
	x = clampInt(x+int(float64(settings.FollowOffsetX)*dpi), work.X, max(work.X, work.X+work.Width-width))
	y = clampInt(y+int(float64(settings.FollowOffsetY)*dpi), work.Y, max(work.Y, work.Y+work.Height-height))
	return x, y
}
