package mascot

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
)

// NativeView is shared by the floating window and the settings preview. Its
// bitmaps belong to mygo; it has no browser, script bridge or background frame
// loop. Invisible/unmounted views request no frames.
type NativeView struct {
	Scene                             *NativeScene
	Preview                           bool
	OnDrag, OnSettings                func()
	OnFrame                           func()
	OnState                           func(string)
	dataDir                           string
	imageName                         string
	imageSource                       image.Image
	bitmap                            *ui.Bitmap
	pixels                            *image.NRGBA
	depth                             []float32
	outlined                          *image.RGBA
	alpha                             []uint8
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
	// Input wakes an idle view but never bypasses the 30 FPS drawing budget.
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
		v.Scene.last = v.Scene.at(now)
		for _, p := range v.pending {
			if now.Sub(p.at) < 250*time.Millisecond {
				v.Scene.Input(p.input, p.at)
			}
		}
		v.pending = nil
		v.dirty = true
	} else {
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
	v.bitmap = nil
	v.pixels = nil
	v.outlined = nil
	v.depth = nil
	v.alpha = nil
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
	if root.RightClicked() && !v.Preview && v.OnSettings != nil {
		v.OnSettings()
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
	// Match the former renderer's one-pixel budget. Supersampling quadruples
	// raster work without changing the character's actual displayed dimensions.
	samples := 1
	w, h := max(1, int(math.Round(float64(width)*float64(samples)))), max(1, int(math.Round(float64(height)*float64(samples))))
	interval := time.Second / 6
	if v.Scene.busy {
		interval = time.Second / 30
	} else if v.Scene.State() == "sleeping" {
		interval = time.Second / 2
	}
	if v.bitmap == nil || v.dirty || p.Now().Sub(v.lastFrame) >= interval || v.pixels.Rect.Dx() != w || v.pixels.Rect.Dy() != h {
		v.Scene.Advance(p.Now())
		if v.pixels == nil || v.pixels.Rect.Dx() != w || v.pixels.Rect.Dy() != h {
			v.pixels = image.NewNRGBA(image.Rect(0, 0, w, h))
			v.depth = make([]float32, w*h)
		}
		if s.Appearance == "image" && v.imageSource != nil {
			v.Scene.regions = [5][4]float64{{0, 0, 1, 1}}
			clear(v.pixels.Pix)
			source := v.imageSource.Bounds()
			scale := min(float64(w)/float64(source.Dx()), float64(h)/float64(source.Dy()))
			iw, ih := int(float64(source.Dx())*scale), int(float64(source.Dy())*scale)
			target := image.Rect((w-iw)/2, (h-ih)/2, (w+iw)/2, (h+ih)/2)
			draw.BiLinear.Scale(v.pixels, target, v.imageSource, source, draw.Src, nil)
		} else {
			rasterInto(v.pixels, v.depth, v.Scene.model(w, h), v.Scene.texture)
		}
		v.outline(float64(samples)*s.OutlineWidth, int(padding)*samples)
		if v.bitmap == nil {
			v.bitmap = ui.NewBitmap(v.outlined)
		} else {
			v.bitmap.Update(v.outlined)
		}
		v.lastFrame = p.Now()
		v.dirty = false
		v.Frames++
		if v.OnState != nil {
			v.OnState(v.Scene.State())
		}
		if v.OnFrame != nil {
			v.OnFrame()
		}
	}
	p.Image(v.bitmap, ui.Rect{X: v.content.X - padding, Y: v.content.Y - padding, W: width + 2*padding, H: height + 2*padding}, ui.Contain)
	v.paintLabels(p)
	interval = time.Second / 6
	if v.Scene.busy {
		interval = time.Second / 30
	} else if v.Scene.State() == "sleeping" {
		interval = time.Second / 2
	}
	p.After(max(time.Millisecond, interval-p.Now().Sub(v.lastFrame)))
}

// outline adds transparent padding before dilating alpha. The original model's
// pixels and position stay unchanged when the user changes border thickness.
func (v *NativeView) outline(radius float64, pad int) {
	w, h := v.pixels.Rect.Dx()+2*pad, v.pixels.Rect.Dy()+2*pad
	if v.outlined == nil || v.outlined.Rect.Dx() != w || v.outlined.Rect.Dy() != h {
		v.outlined = image.NewRGBA(image.Rect(0, 0, w, h))
		v.alpha = make([]uint8, w*h)
	}
	clear(v.outlined.Pix)
	clear(v.alpha)
	rad := int(math.Ceil(radius))
	fraction := radius - math.Floor(radius)
	// Most of the window is transparent. Track the occupied rectangle during
	// the horizontal pass so dilation/compositing do not rescan empty margins.
	x0, y0, x1, y1 := w, h, 0, 0
	for y := 0; y < v.pixels.Rect.Dy(); y++ {
		for x := 0; x < v.pixels.Rect.Dx(); x++ {
			i := y*v.pixels.Stride + x*4
			a := v.pixels.Pix[i+3]
			if a == 0 {
				continue
			}
			if rad == 0 {
				j := (y+pad)*v.outlined.Stride + (x+pad)*4
				v.outlined.Pix[j] = uint8(uint32(v.pixels.Pix[i]) * uint32(a) / 255)
				v.outlined.Pix[j+1] = uint8(uint32(v.pixels.Pix[i+1]) * uint32(a) / 255)
				v.outlined.Pix[j+2] = uint8(uint32(v.pixels.Pix[i+2]) * uint32(a) / 255)
				v.outlined.Pix[j+3] = a
				continue
			}
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x+1), max(y1, y+1)
			for dx := -rad; dx <= rad; dx++ {
				at := (y+pad)*w + x + pad + dx
				if at < 0 || at >= len(v.alpha) {
					continue
				}
				aa := a
				if fraction > 0 && abs(dx) == rad {
					aa = uint8(float64(a) * fraction)
				}
				v.alpha[at] = max(v.alpha[at], aa)
			}
		}
	}
	if x1 == 0 || y1 == 0 {
		return
	}
	for y := max(0, y0+pad-rad); y < min(h, y1+pad+rad); y++ {
		for x := max(0, x0+pad-rad); x < min(w, x1+pad+rad); x++ {
			a := uint8(0)
			for dy := -rad; dy <= rad; dy++ {
				yy := y + dy
				if yy < 0 || yy >= h {
					continue
				}
				aa := v.alpha[yy*w+x]
				if fraction > 0 && abs(dy) == rad {
					aa = uint8(float64(aa) * fraction)
				}
				a = max(a, aa)
			}
			i := y*v.outlined.Stride + x*4
			v.outlined.Pix[i], v.outlined.Pix[i+1], v.outlined.Pix[i+2], v.outlined.Pix[i+3] = uint8(uint32(241)*uint32(a)/255), uint8(uint32(238)*uint32(a)/255), uint8(uint32(226)*uint32(a)/255), a
		}
	}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			j := y*v.pixels.Stride + x*4
			a := uint32(v.pixels.Pix[j+3])
			if a == 0 {
				continue
			}
			i := (y+pad)*v.outlined.Stride + (x+pad)*4
			inv := 255 - a
			v.outlined.Pix[i] = uint8((uint32(v.pixels.Pix[j])*a + uint32(v.outlined.Pix[i])*inv) / 255)
			v.outlined.Pix[i+1] = uint8((uint32(v.pixels.Pix[j+1])*a + uint32(v.outlined.Pix[i+1])*inv) / 255)
			v.outlined.Pix[i+2] = uint8((uint32(v.pixels.Pix[j+2])*a + uint32(v.outlined.Pix[i+2])*inv) / 255)
			v.outlined.Pix[i+3] = uint8(a + uint32(v.outlined.Pix[i+3])*inv/255)
		}
	}
}
func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func (v *NativeView) paintLabels(p *ui.Painter) {
	s := v.Scene
	camera := makeNativeCamera(int(v.content.W), int(v.content.H), s.spin)
	if s.State() == "sleeping" {
		at := camera.project(s.headCenter().add(v3(.5, .5, 0)))
		size := v.content.W * .063
		for i, factor := range []float32{1, .8, .65} {
			phase := (s.now/1000 - float64(i)*.45) / 2.4 * 2 * math.Pi
			rise := float32((1 - math.Cos(phase)) * 4)
			x, y := v.content.X+at.X+float32(i)*size*.7, v.content.Y+at.Y-rise
			p.Text(x+1, y+2, "Z", size*factor, ui.RGBA(30, 24, 10, .22))
			p.Text(x, y, "Z", size*factor, ui.RGBA(247, 230, 168, float32(.55+.45*(1-math.Cos(phase))/2)))
		}
	}
	for _, label := range s.labels {
		age := (s.now - label.born) / 780
		if age < 0 || age > 1 {
			continue
		}
		at := camera.project(label.at)
		alpha := min(1, age/.18) * (1 - age)
		if label.gone > 0 {
			alpha *= 1 - clamp((s.now-label.gone)/240, 0, 1)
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
