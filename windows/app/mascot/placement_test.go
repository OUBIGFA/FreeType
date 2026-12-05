package mascot

import "testing"

func TestFollowPositionCornersOffsetsAndScreenEdges(t *testing.T) {
	settings := DefaultSettings()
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
	if x < 0 || x+200 > 1920 || y < 0 || y+150 > 1080 || y+150 > candidate.Y {
		t.Fatalf("clamp must avoid candidate: %d,%d", x, y)
	}
}
