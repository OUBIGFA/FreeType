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
	x += int(float64(settings.FollowOffsetX) * dpi)
	y += int(float64(settings.FollowOffsetY) * dpi)
	x = clampInt(x, work.X, max(work.X, work.X+work.Width-width))
	y = clampInt(y, work.Y, max(work.Y, work.Y+work.Height-height))
	pet := PlacementRect{x, y, width, height}
	if pet.X < candidate.X+candidate.Width && pet.X+pet.Width > candidate.X && pet.Y < candidate.Y+candidate.Height && pet.Y+pet.Height > candidate.Y {
		if candidate.Y-height-gap >= work.Y {
			y = candidate.Y - height - gap
		} else if candidate.Y+candidate.Height+gap+height <= work.Y+work.Height {
			y = candidate.Y + candidate.Height + gap
		} else if candidate.X-width-gap >= work.X {
			x = candidate.X - width - gap
		} else if candidate.X+candidate.Width+gap+width <= work.X+work.Width {
			x = candidate.X + candidate.Width + gap
		}
	}
	return x, y
}
