package mascot

import (
	"math"
	"testing"
	"time"
)

func TestFollowMotionApproachesWithoutJumpingOrOvershooting(t *testing.T) {
	for _, dpi := range []float64{1, 1.5, 2} {
		motion := followMotion{targetX: 800 * dpi, targetY: 600 * dpi}
		finished := false
		frames := 0
		for ; frames < 400; frames++ {
			previousX, previousY := motion.x, motion.y
			_, _, finished = motion.advance(followFrameInterval, dpi)
			if math.Hypot(motion.x-previousX, motion.y-previousY) > 12*dpi || motion.x < previousX || motion.y < previousY || motion.x > motion.targetX || motion.y > motion.targetY {
				t.Fatalf("unexpected motion at dpi %v: %+v", dpi, motion)
			}
			if finished {
				break
			}
		}
		if !finished || frames < 60 || motion.x != motion.targetX || motion.y != motion.targetY {
			t.Fatalf("motion did not settle gradually: %+v after %d frames", motion, frames)
		}
	}
}

func TestFollowMotionRetargetsAndLimitsDelayedFrames(t *testing.T) {
	motion := followMotion{targetX: 600, targetY: 200}
	for range 15 {
		motion.advance(followFrameInterval, 1)
	}
	previousX, previousY := motion.x, motion.y
	motion.targetX, motion.targetY = -200, -500
	motion.advance(followFrameInterval, 1)
	if motion.x >= previousX || motion.y >= previousY || math.Hypot(motion.x-previousX, motion.y-previousY) > 12 {
		t.Fatalf("retarget jumped or kept moving away: %+v", motion)
	}
	previousX, previousY = motion.x, motion.y
	motion.advance(3*time.Second, 1)
	if math.Hypot(motion.x-previousX, motion.y-previousY) > 36.1 {
		t.Fatalf("a delayed frame jumped to the target: %+v", motion)
	}
}
