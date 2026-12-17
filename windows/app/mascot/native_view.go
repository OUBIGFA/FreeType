package mascot

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
)

// NativeView is shared by the floating window and the settings preview. Its
// bitmaps belong to mygo; it has no browser or script bridge. A render worker
// draws its pixels; invisible or unmounted views request no frames.
type NativeView struct {
	Scene                             *NativeScene
	Preview                           bool
	OnDrag, OnRightClick              func()
	OnFrame                           func()
	OnState                           func(string)
	dataDir                           string
	imageName                         string
	imageSource                       image.Image
	worker                            *nativeWorker
	job, spareJob                     *nativeJob // in flight on the worker; recycled buffer container
	bitmap                            *ui.Bitmap
	pixels, spare                     *image.RGBA // shown by bitmap; free for the next job
	cols, rows                        int         // output size of the newest job
	inline                            bool        // tests: wait for every frame
	fresh                             bool        // shown again: draw before showing an old pose
	dirty, paused, destroyed, pressed bool
	lastFrame                         time.Time
	pending                           []struct {
		input CatInput
		at    time.Time
	}
	content ui.Rect
	Frames  uint64
	Error   error
}

// Busy poses draw at the upstream 60 FPS. Quiet poses only breathe: with
// anti-aliased edges moving a fraction of a pixel per frame, 15 frames a
// second while idle and 12 while asleep, as upstream, look continuous. Every
// frame costs a present, so the quiet rates also bound the idle CPU use.
const (
	busyFrameRate     = 60
	idleFrameRate     = 15
	sleepingFrameRate = 12
)

func NewNativeView(settings Settings, cats []CustomCat, dataDir string, now time.Time) *NativeView {
	v := &NativeView{Scene: NewNativeScene(settings, cats, now), dataDir: dataDir, dirty: true}
	v.Apply(settings, cats)
	return v
}

func (v *NativeView) Apply(settings Settings, cats []CustomCat) {
	if v.destroyed {
		return
	}
	v.Scene.Apply(settings, cats)
	v.dirty = true
	if settings.Appearance != "image" {
		v.Error = nil
		v.imageSource = nil
		v.imageName = ""
	}
	if settings.Appearance == "image" && settings.ImageFile != v.imageName {
		v.imageName = settings.ImageFile
		v.imageSource = nil
		v.Error = nil
		if filepath.Base(settings.ImageFile) != settings.ImageFile || filepath.Ext(settings.ImageFile) != ".png" {
			v.Error = os.ErrInvalid
			return
		}
		file, err := os.Open(filepath.Join(v.dataDir, "images", settings.ImageFile))
		if err != nil {
			v.Error = err
			return
		}
		defer file.Close()
		v.imageSource, _, v.Error = image.Decode(file)
	}
}
func (v *NativeView) Input(input CatInput, now time.Time) {
	if v.destroyed {
		return
	}
	if v.paused {
		v.pending = append(v.pending, struct {
			input CatInput
			at    time.Time
		}{input, now})
		if len(v.pending) > 16 {
			v.pending = v.pending[len(v.pending)-16:]
		}
		return
	}
	v.Scene.Input(input, now)
	// Input wakes an idle view but never bypasses the busy drawing budget.
	v.Scene.busy = true
}
func (v *NativeView) Action(action string, now time.Time) {
	if !v.destroyed {
		v.Scene.Action(action, now)
		v.dirty = true
	}
}
func (v *NativeView) SetVisible(visible bool, now time.Time) {
	if v.destroyed {
		return
	}
	v.paused = !visible
	if visible {
		v.fresh = true
		v.Scene.last = v.Scene.at(now)
		for _, p := range v.pending {
			if now.Sub(p.at) < 250*time.Millisecond {
				v.Scene.Input(p.input, p.at)
			}
		}
		v.pending = nil
		v.dirty = true
	} else {
		// A hidden view keeps no worker or sample buffers.
		v.stopWorker()
		v.spare = nil
		v.spareJob = nil
		v.Scene.clearInput()
		// Hiding can swallow the pointer release. Do not resume a held pet or
		// its effectively unlimited purr after the window is shown again.
		v.Scene.pet = false
		v.Scene.happyUntil = 0
		v.pressed = false
		if v.OnState != nil {
			v.OnState("hidden")
		}
	}
}
func (v *NativeView) Destroy() {
	v.destroyed = true
	v.stopWorker()
	v.bitmap, v.pixels, v.spare, v.spareJob = nil, nil, nil, nil
	v.pending = nil
	v.imageSource = nil
	v.Scene = nil
	if v.OnState != nil {
		v.OnState("hidden")
	}
}
func (v *NativeView) IsDestroyed() bool { return v.destroyed }

func (v *NativeView) View(c *ui.Context) ui.Element {
	if !v.Preview {
		c.Root().Background(ui.Transparent)
	}
	root := ui.Box(c).Fill()
	if v.destroyed {
		return root
	}
	v.Scene.reduceMotion = c.Preferences().ReduceMotion
	opacity := float32(v.Scene.settings.Opacity)
	if v.Scene.settings.StreamGreenScreen {
		opacity = 1
		for _, b := range CaptureBackgrounds {
			if b.Value == v.Scene.settings.CaptureBackground {
				root.Background(ui.Hex(b.Color))
			}
		}
	}
	root.Opacity(opacity).Draw(v.paint)
	x, y, over := root.PointerPosition()
	pressed := root.Pressed()
	if pressed && !v.pressed {
		px, py := x+root.Bounds().X, y+root.Bounds().Y
		if v.headHit(px, py) {
			side := -1.
			if px < v.content.X+v.content.W/2 {
				side = 1
			}
			v.Scene.Pet(true, side, c.Now())
			v.dirty = true
		} else if !v.Preview && v.OnDrag != nil {
			v.OnDrag()
		}
	}
	if !pressed && v.pressed && v.Scene.pet {
		v.Scene.Pet(false, 0, c.Now())
		v.dirty = true
	}
	v.pressed = pressed
	if over && v.Preview && v.content.W > 0 {
		// Follow the displayed model's content, including letterboxing and
		// outline padding, in the same coordinates before and during a press.
		px := (float64(x+root.Bounds().X-v.content.X)/float64(v.content.W) - .5) * 2
		py := (float64(y+root.Bounds().Y-v.content.Y)/float64(v.content.H) - .33) * 2
		if !v.Scene.pointer || px != v.Scene.px || py != v.Scene.py {
			v.Scene.pointer, v.Scene.px, v.Scene.py = true, px, py
			v.Scene.motionAt = v.Scene.at(c.Now())
			v.Scene.busy = true
		}
	}
	if root.RightClicked() && !v.Preview && v.OnRightClick != nil {
		v.OnRightClick()
	}
	return root
}

func (v *NativeView) headHit(x, y float32) bool {
	if v.content.W == 0 || v.content.H == 0 {
		return false
	}
	r := v.Scene.regions[0]
	nx, ny := float64((x-v.content.X)/v.content.W), float64((y-v.content.Y)/v.content.H)
	return nx >= r[0] && nx <= r[0]+r[2] && ny >= r[1] && ny <= r[1]+r[3]
}

func (v *NativeView) paint(p *ui.Painter, r ui.Rect) {
	if v.destroyed || v.paused || v.Error != nil || r.W <= 0 || r.H <= 0 {
		return
	}
	s := v.Scene.settings
	bw, bh := BaseDimensions(s.KeyboardLayout)
	padding := float32(OutlinePadding(s.OutlineWidth))
	width, height := float32(math.Round(bw*s.Scale)), float32(math.Round(bh*s.Scale))
	if v.Preview {
		basis := max(.75, s.Scale)
		fit := min(float64(max(1, r.W-2*padding))/(bw*basis), float64(max(1, r.H-2*padding))/(bh*basis))
		width, height = float32(bw*s.Scale*fit), float32(bh*s.Scale*fit)
	}
	v.content = ui.Rect{X: r.X + (r.W-width)/2, Y: r.Y + (r.H-height)/2, W: width, H: height}
	outer := ui.Rect{X: v.content.X - padding, Y: v.content.Y - padding, W: width + 2*padding, H: height + 2*padding}
	// Draw device pixels, capped as upstream caps its WebGL pixel ratio, on
	// whole device-pixel edges, so the bitmap shows 1:1 without resampling.
	scale := p.Scale()
	density := min(scale, maxNativeDensity)
	cols, rows := int(math.Round(float64(outer.W*density))), int(math.Round(float64(outer.H*density)))
	if density == scale {
		x0, y0 := float32(math.Round(float64(outer.X*scale))), float32(math.Round(float64(outer.Y*scale)))
		x1, y1 := float32(math.Round(float64((outer.X+outer.W)*scale))), float32(math.Round(float64((outer.Y+outer.H)*scale)))
		cols, rows = int(x1-x0), int(y1-y0)
		outer = ui.Rect{X: x0 / scale, Y: y0 / scale, W: (x1 - x0) / scale, H: (y1 - y0) / scale}
	}
	cols, rows = max(1, cols), max(1, rows)
	now := p.Now()
	// The first frame, a resized one, the first after showing again and one
	// for changed settings or a requested action must not leave an old pose
	// on screen: they draw at once, after any frame still in flight. Other
	// frames are pipelined: a paint shows what the worker drew since the
	// previous paint and starts the next frame, so the UI thread never waits
	// and each present shows a new pose.
	resized := cols != v.cols || rows != v.rows
	urgent := v.bitmap == nil || v.fresh || resized || v.dirty
	v.collect(urgent || v.inline)
	rate := v.frameRate()
	interval := time.Second / time.Duration(rate)
	due := now.Sub(v.lastFrame) >= interval-min(interval/4, 4*time.Millisecond)
	if v.job == nil && (urgent || due) {
		pad := min(int(math.Round(float64(padding*density))), (min(cols, rows)-1)/2)
		v.start(now, cols, rows, pad, float64(density))
		v.collect(urgent || v.inline)
		v.fresh, due = false, false
	}
	if v.bitmap != nil {
		p.ImageRegion(v.bitmap, ui.Rect{}, outer, ui.ImageOptions{})
	}
	v.paintLabels(p, now)
	switch {
	case v.job != nil && due:
		p.AnimationFrame() // the worker is late: show its frame at the next refresh
	default:
		// The frame just started may have woken or settled the scene.
		p.AnimationFrameRate(float32(v.frameRate()))
	}
}

func (v *NativeView) frameRate() int {
	switch {
	case v.Scene.busy:
		return busyFrameRate
	case v.Scene.State() == "sleeping":
		return sleepingFrameRate
	}
	return idleFrameRate
}

// start advances the scene and hands its draw state to the worker. The scene
// does not build the next frame until the worker returns the previous one (collect).
func (v *NativeView) start(now time.Time, cols, rows, pad int, density float64) {
	s := v.Scene.settings
	v.Scene.Advance(now)
	if v.worker == nil {
		v.worker = startNativeWorker()
	}
	job := v.spareJob
	if job == nil {
		job = &nativeJob{}
	}
	v.spareJob = nil
	job.triangles = nil
	job.strokes = nil
	job.texture = nil
	job.picture = nil
	job.useGPU = false
	job.fallbackNeeded = false
	job.w = max(1, cols-2*pad)
	job.h = max(1, rows-2*pad)
	job.pad = pad
	job.samples = nativeSamples
	job.outline = s.OutlineWidth * density
	job.out = v.spare
	v.spare = nil
	if s.Appearance == "image" && v.imageSource != nil {
		v.Scene.regions = [5][4]float64{{0, 0, 1, 1}}
		job.picture, job.samples = v.imageSource, 1
	} else if v.worker.usesGPU() {
		job.useGPU = true
		v.Scene.buildGPUFrame(job.w, job.h, &job.gpu)
	} else {
		job.triangles, job.texture = v.Scene.model(job.w*job.samples, job.h*job.samples), v.Scene.texture
		job.strokes = v.Scene.strokes
	}
	v.worker.jobs <- job
	v.job, v.lastFrame, v.dirty, v.cols, v.rows = job, now, false, cols, rows
}

// collect shows the worker's finished frame, waiting for it if asked. The
// pixels the bitmap showed before become the next job's.
func (v *NativeView) collect(wait bool) {
	if v.job == nil {
		return
	}
	var job *nativeJob
	if wait {
		job = <-v.worker.done
	} else {
		select {
		case job = <-v.worker.done:
		default:
			return
		}
	}
	out := job.out
	job.out = nil
	v.job = nil
	v.spareJob = job
	if job.fallbackNeeded {
		v.spare = out
		v.dirty = true
		return
	}
	if v.bitmap == nil {
		v.bitmap = ui.NewBitmap(out)
	} else {
		v.bitmap.Update(out)
	}
	v.pixels, v.spare = out, v.pixels
	v.Frames++
	if v.OnState != nil {
		v.OnState(v.Scene.State())
	}
	if v.OnFrame != nil {
		v.OnFrame()
	}
}

func (v *NativeView) stopWorker() {
	if v.worker == nil {
		return
	}
	v.collect(true)
	v.worker.stop()
	v.worker = nil
}

// paintLabels draws key letters and sleep letters as text over the model,
// at the time of the paint.
func (v *NativeView) paintLabels(p *ui.Painter, at time.Time) {
	s := v.Scene
	now := s.at(at)
	camera := makeNativeCamera(int(v.content.W), int(v.content.H), s.spin)
	if s.State() == "sleeping" {
		at := camera.project(s.headCenter().add(v3(.5, .5, 0)))
		size := v.content.W * .063
		for i, factor := range []float32{1, .8, .65} {
			phase := (now/1000 - float64(i)*.45) / 2.4 * 2 * math.Pi
			rise := float32((1 - math.Cos(phase)) * 4)
			x, y := v.content.X+at.X+float32(i)*size*.7, v.content.Y+at.Y-rise
			p.Text(x+1, y+2, "Z", size*factor, ui.RGBA(30, 24, 10, .22))
			p.Text(x, y, "Z", size*factor, ui.RGBA(247, 230, 168, float32(.55+.45*(1-math.Cos(phase))/2)))
		}
	}
	for _, label := range s.labels {
		age := (now - label.born) / 780
		if age < 0 || age > 1 {
			continue
		}
		at := camera.project(label.at)
		alpha := min(1, age/.18) * (1 - age)
		if label.gone > 0 {
			alpha *= 1 - clamp((now-label.gone)/240, 0, 1)
		}
		size := float32(12)
		span := ui.Span{Text: label.text, Size: size, Weight: 700, Color: ui.RGBA(34, 33, 29, float32(alpha))}
		tw, th := p.MeasureText(0, span)
		r := ui.Rect{X: v.content.X + at.X - tw/2 - 7, Y: v.content.Y + at.Y - th/2 - 2 - float32(age)*th, W: tw + 14, H: th + 4}
		p.Fill(r, ui.RGBA(255, 253, 246, float32(alpha)), 7)
		p.Stroke(r, ui.RGBA(20, 20, 18, float32(.12*alpha)), 7, 1)
		p.RichText(r.X+7, r.Y+2, 0, span)
	}
}
