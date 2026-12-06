package desktoptest

import (
	"slices"
	"testing"
	"time"
)

// CheckSmoothFrames reports frame times recorded by a real window during
// span after an animation started. Counting frames alone misses long stalls,
// and a state name alone misses animations that still draw at an idle rate.
func CheckSmoothFrames(t *testing.T, name string, frames []time.Time, span time.Duration, minFrames int, maxGap time.Duration) {
	t.Helper()
	var gaps []time.Duration
	for i := 1; i < len(frames) && frames[i].Sub(frames[0]) <= span; i++ {
		gaps = append(gaps, frames[i].Sub(frames[i-1]))
	}
	if len(gaps) == 0 {
		t.Errorf("%s drew no frames", name)
		return
	}
	slices.Sort(gaps)
	t.Logf("%s: %d frames in %v; median gap %v; max gap %v", name, len(gaps)+1, span, gaps[len(gaps)/2], gaps[len(gaps)-1])
	if len(gaps)+1 < minFrames || gaps[len(gaps)-1] > maxGap {
		t.Errorf("%s was not smooth: %d frames in %v, max gap %v", name, len(gaps)+1, span, gaps[len(gaps)-1])
	}
}
