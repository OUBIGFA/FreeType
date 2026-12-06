package mascot

import (
	"math"
	"time"
)

// followFrameInterval is one 60 Hz refresh. Real motion steps at each
// vertical blank of the display (paceFollowMotion) with its measured time.
const followFrameInterval = time.Second / 60

type followMotion struct {
	x, y, targetX, targetY float64
}

func (motion *followMotion) advance(elapsed time.Duration, dpi float64) (int, int, bool) {
	seconds := min(elapsed.Seconds(), 0.05)
	deltaX, deltaY := motion.targetX-motion.x, motion.targetY-motion.y
	distance := math.Hypot(deltaX, deltaY)
	if distance <= 0.5*dpi {
		motion.x, motion.y = motion.targetX, motion.targetY
		return int(math.Round(motion.x)), int(math.Round(motion.y)), true
	}
	travel := min(distance*-math.Expm1(-seconds/0.28), 720*dpi*seconds)
	motion.x += deltaX * travel / distance
	motion.y += deltaY * travel / distance
	return int(math.Round(motion.x)), int(math.Round(motion.y)), false
}
