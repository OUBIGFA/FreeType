package mascot

type PlacementRect struct{ X, Y, Width, Height int }

func FollowPosition(candidate, work PlacementRect, width, height int, settings Settings, dpi float64) (int, int) {
	gap := int(float64(settings.FollowDistance) * dpi)
	x, y := candidate.X-width-gap, candidate.Y-height-gap
	if settings.FollowCorner == "top-right" || settings.FollowCorner == "bottom-right" {
		x = candidate.X + candidate.Width + gap
	}
	if settings.FollowCorner == "bottom-left" || settings.FollowCorner == "bottom-right" {
		y = candidate.Y + candidate.Height + gap
	}
	x = clampInt(x, work.X, max(work.X, work.X+work.Width-width))
	y = clampInt(y, work.Y, max(work.Y, work.Y+work.Height-height))
	x = clampInt(x+int(float64(settings.FollowOffsetX)*dpi), work.X, max(work.X, work.X+work.Width-width))
	y = clampInt(y+int(float64(settings.FollowOffsetY)*dpi), work.Y, max(work.Y, work.Y+work.Height-height))
	return x, y
}
