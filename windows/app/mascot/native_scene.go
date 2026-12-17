package mascot

import (
	"image"
	"math"
	"math/rand/v2"
	"reflect"
	"strings"
	"sync/atomic"
	"time"
)

var (
	nextTextureRev atomic.Uint64
	nextLayoutRev  atomic.Uint64
)

type nativePaw struct {
	pos, from, to vec3
	tap           float64
	landed        bool
	key           string
	held          bool
	mode          string
}
type nativeLabel struct {
	text, code string
	born, gone float64
	at         vec3
}
type nativeKeyState struct {
	spec         nativeKey
	at           vec3
	offset, glow float64
	down         bool
}

// NativeScene owns all pose state. Desktop and preview use this same component;
// only the independent mascot process receives system input or plays audio.
type NativeScene struct {
	settings                                                            Settings
	coat                                                                nativeCoat
	texture                                                             *image.NRGBA
	layout                                                              nativeLayout
	keys                                                                []nativeKeyState
	keyIndex                                                            map[string]int
	down                                                                map[string]float64
	paws                                                                [2]nativePaw
	labels                                                              []nativeLabel
	rng                                                                 *rand.Rand
	start                                                               time.Time
	now, last, lastInput, lastKey, lastMouse, sleepAt                   float64
	blinkAt, blinkUntil, happyUntil, nextAct, actUntil, wokeAt          float64
	act                                                                 string
	pet                                                                 bool
	petSide                                                             float64
	mouseDown                                                           bool
	buttons                                                             map[string]bool
	mousePressedAt                                                      float64
	reduceMotion                                                        bool
	pointer                                                             bool
	px, py, rawX, rawY, smoothX, smoothY, wigX, wigZ, wheelAt, wheelDir float64
	phase, turn, nod, tilt, lid, gazeX, gazeY                           float64
	loaf, curl, low, tailDown, mouseLean                                float64
	sx, fwd, fwdGoal, thump, thumpSide, rate, lastGaze                  float64
	spin                                                                float64
	demoNext                                                            float64
	demoIndex                                                           int
	demo                                                                bool
	busy                                                                bool
	quiet                                                               bool    // the last frame left every eased joint at rest
	motionAt                                                            float64 // when the latest pose target changed
	// Camera and projected hit areas are updated only when the model draws.
	camera     nativeCamera
	regions    [5][4]float64
	triangles  []nativeTriangle
	strokes    []nativeStroke
	strokePts  []nativeStrokePoint
	projected  []nativeVertex
	world      []vec3
	meshes     map[[2]int]*modelMesh
	slabs      map[[4]float64]modelMesh
	keySpecs   []gpuKeySpec
	textureRev uint64
	layoutRev  uint64
}

func NewNativeScene(settings Settings, cats []CustomCat, now time.Time) *NativeScene {
	s := &NativeScene{start: now, rng: rand.New(rand.NewPCG(7, 13)), down: make(map[string]float64), buttons: make(map[string]bool), keyIndex: make(map[string]int), meshes: make(map[[2]int]*modelMesh), slabs: make(map[[4]float64]modelMesh), lastKey: -1e9, lastMouse: -1e9, sleepAt: -1, blinkAt: 2500, nextAct: 6000, wokeAt: -1e9, wheelAt: -1e9, smoothX: .5, smoothY: .5}
	for i := range s.paws {
		sign := float64(i*2 - 1)
		s.paws[i] = nativePaw{pos: v3(sign*.23, .11, .76), tap: -1e9, landed: true, mode: "rest"}
	}
	s.Apply(settings, cats)
	return s
}

func (s *NativeScene) at(now time.Time) float64 {
	return float64(now.Sub(s.start)) / float64(time.Millisecond)
}
func (s *NativeScene) random(lo, hi float64) float64 { return mix(lo, hi, s.rng.Float64()) }
func (s *NativeScene) dir() float64 {
	if s.settings.LeftMouse {
		return -1
	}
	return 1
}
func (s *NativeScene) mousePaw() int {
	if s.settings.LeftMouse {
		return 1
	}
	return 0
}
func (s *NativeScene) mousePosition() vec3 {
	center := .2825 + (7.5-s.layout.Units/2)*.18
	return v3((center-s.layout.Units/2*.18-.445)*s.dir()+clamp(s.wigX, -.16, .16), 0, 1.08+s.wigZ)
}

func (s *NativeScene) Apply(settings Settings, cats []CustomCat) {
	settings = settings.Sanitized()
	coat := resolveNativeCoat(settings.Coat, cats)
	if s.texture == nil || !reflect.DeepEqual(coat, s.coat) {
		s.coat = coat
		s.texture = buildNativeTexture(coat)
		s.textureRev = nextTextureRev.Add(1)
	}
	if len(s.keys) == 0 || settings.KeyboardLayout != s.settings.KeyboardLayout || settings.LeftMouse != s.settings.LeftMouse {
		s.layout = nativePresets.Layouts[settings.KeyboardLayout]
		s.layoutRev = nextLayoutRev.Add(1)
		clear(s.keyIndex)
		s.keys = make([]nativeKeyState, 0, len(s.layout.Keys))
		s.keySpecs = make([]gpuKeySpec, 0, len(s.layout.Keys))
		center := .2825 + (7.5-s.layout.Units/2)*.18
		direction := 1.
		if settings.LeftMouse {
			direction = -1
		}
		for _, k := range s.layout.Keys {
			x := .2825 + (7.5-(k.X+k.Width/2))*.18
			z := .92 + (s.layout.Rows-(k.Y+k.Height/2))*.18
			at := v3(center*direction+x-center, .145, z)
			s.keyIndex[k.Code] = len(s.keys)
			s.keys = append(s.keys, nativeKeyState{spec: k, at: at, offset: x - center})
			s.keySpecs = append(s.keySpecs, gpuKeySpec{width: k.Width, height: k.Height, at: at})
		}
		s.clearInput()
	}
	if settings.PrivacyMode || !settings.ShowKeyLabels {
		s.labels = nil
	}
	if settings.PrivacyMode != s.settings.PrivacyMode {
		s.clearInput()
	}
	if settings.IdleActions != s.settings.IdleActions {
		s.act = ""
		s.nextAct = s.now + s.random(6000, 11000)
	}
	s.settings = settings
}

func (s *NativeScene) wake(t float64) {
	if s.sleepAt >= 0 {
		s.sleepAt = -1
		s.blinkUntil = t + 320
		s.blinkAt = t + 620
		s.wokeAt = t
	}
	s.lastInput = t
	s.act = ""
	s.nextAct = t + s.random(6000, 11000)
}
func nativeKeyPaw(code string) int {
	if strings.Contains("|Escape|F1|F2|F3|F4|F5|Backquote|Digit1|Digit2|Digit3|Digit4|Digit5|Tab|KeyQ|KeyW|KeyE|KeyR|KeyT|CapsLock|KeyA|KeyS|KeyD|KeyF|KeyG|ShiftLeft|KeyZ|KeyX|KeyC|KeyV|KeyB|ControlLeft|AltLeft|MetaLeft|", "|"+code+"|") {
		return 1
	}
	return 0
}
func (s *NativeScene) land(i int, t float64) {
	p := &s.paws[i]
	p.landed = true
	s.thump = 1
	s.thumpSide = float64(i*2 - 1)
	if index, ok := s.keyIndex[p.key]; ok {
		k := &s.keys[index]
		k.glow = 1
		_, k.down = s.down[p.key]
		if s.settings.ShowKeyLabels && !s.settings.PrivacyMode {
			gone := 0.
			if !k.down {
				gone = t + 160
			}
			s.labels = append(s.labels, nativeLabel{text: k.spec.Label, code: p.key, born: t, gone: gone, at: v3(k.at.x, .75, k.at.z)})
			if len(s.labels) > 24 {
				s.labels = s.labels[len(s.labels)-24:]
			}
		}
	}
	p.key = ""
}
func (s *NativeScene) strike(i int, at vec3, code string, t float64) {
	p := &s.paws[i]
	if !p.landed {
		s.land(i, t)
	}
	p.from, p.to, p.tap, p.landed, p.key, p.mode = p.pos, at, t, false, code, "key"
	if p.from.y > .8 {
		p.tap -= 30
	}
	s.lastKey = t
	s.rate = min(12, s.rate+1)
}
func (s *NativeScene) keyUp(code string, t float64) {
	delete(s.down, code)
	if i, ok := s.keyIndex[code]; ok {
		s.keys[i].down = false
	}
	for i := range s.labels {
		if s.labels[i].code == code && s.labels[i].gone == 0 {
			s.labels[i].gone = t
		}
	}
	for i := range s.paws {
		s.paws[i].held = false
	}
	for code := range s.down {
		s.paws[nativeKeyPaw(code)].held = true
	}
}
func (s *NativeScene) clearInput() {
	clear(s.down)
	clear(s.buttons)
	for i := range s.keys {
		s.keys[i].down = false
	}
	for i := range s.paws {
		s.paws[i].held = false
	}
	s.mouseDown = false
	s.labels = nil
}

func (s *NativeScene) Input(input CatInput, now time.Time) {
	t := s.at(now)
	s.motionAt = t
	switch input.Kind {
	case "reset":
		s.clearInput()
		s.wake(t)
	case "keyDown":
		if input.Repeat {
			return
		}
		if _, ok := s.down[input.Code]; ok {
			return
		}
		s.wake(t)
		side := nativeKeyPaw(input.Code)
		if input.Code == "Space" && t-s.lastMouse < 1600 {
			side = 1 - s.mousePaw()
		}
		at := v3(float64(side*2-1)*.8, .29, 1.47)
		if i, ok := s.keyIndex[input.Code]; ok {
			at = s.keys[i].at
			at.y = .29
			s.lastGaze = s.keys[i].offset
			if input.Code == "Space" {
				at.x += float64(side*2-1) * .3
			}
		}
		s.down[input.Code] = t
		s.paws[side].held = true
		s.strike(side, at, input.Code, t)
	case "keyUp":
		s.keyUp(input.Code, t)
	case "privacyTap":
		s.wake(t)
		side := 0
		if input.Side == "Left" {
			side = 1
		}
		s.strike(side, v3(float64(side*2-1)*.6, .29, 1.4), "", t)
	case "mouseDown":
		s.wake(t)
		s.lastMouse = t
		s.buttons[input.Button] = true
		s.mouseDown = true
		s.mousePressedAt = t
	case "mouseUp":
		delete(s.buttons, input.Button)
		s.mouseDown = len(s.buttons) > 0
	case "mouseWheel":
		s.wake(t)
		s.lastMouse = t
		s.wheelAt = t
		s.wheelDir = 1
		if input.Delta < 0 {
			s.wheelDir = -1
		}
	case "mouseMoved":
		s.wake(t)
		s.lastMouse = t
		s.smoothX += (input.NX - s.smoothX) * .2
		s.smoothY += (input.NY - s.smoothY) * .2
		cx := .47
		if s.settings.KeyboardLayout == "104" {
			cx = .49
		}
		s.px = math.Tanh((s.smoothX - cx) * 1.1)
		s.py = math.Tanh((s.smoothY - .33) * 1.1)
		if s.pointer {
			w, h := WindowDimensions(s.settings.KeyboardLayout, s.settings.Scale)
			s.wigX = clamp(s.wigX+(input.NX-s.rawX)*float64(w)*.004, -.16, .16)
			s.wigZ = clamp(s.wigZ-(input.NY-s.rawY)*float64(h)*.004, -.12, .12)
		}
		s.pointer = true
		s.rawX, s.rawY = input.NX, input.NY
	}
}

func (s *NativeScene) Action(action string, now time.Time) {
	t := s.at(now)
	s.motionAt = t
	switch action {
	case "sleep":
		s.demo = false
		s.sleepAt = t
		s.lastKey, s.lastMouse = -1e9, -1e9
		s.clearInput()
	case "wake":
		s.demo = false
		s.wake(t)
		s.clearInput()
	case "mouse":
		s.Input(CatInput{Kind: "mouseWheel", Delta: 120}, now)
	case "typing":
		s.demo = true
		s.demoIndex = 0
		s.demoNext = t
	default:
		s.wake(t)
		s.act = action
		s.actUntil = t + 3200
	}
}
func (s *NativeScene) Pet(down bool, side float64, now time.Time) {
	t := s.at(now)
	s.motionAt = t
	s.pet = down
	if down {
		s.wake(t)
		s.petSide = side
		s.happyUntil = t + 1e9
	} else {
		s.happyUntil = t + 900
	}
}
func (s *NativeScene) State() string {
	if s.sleepAt >= 0 {
		return "sleeping"
	}
	if s.pet || s.now < s.happyUntil {
		return "petting"
	}
	if s.now-s.lastKey < 3000 {
		return "typing"
	}
	if s.now-s.lastMouse < 2200 {
		return "mouse"
	}
	return "idle"
}

func (s *NativeScene) Advance(now time.Time) {
	t := s.at(now)
	// Exponential easing is stable across slow frames. Capping every interval
	// at 50 ms made a sleeping 2 FPS scene advance at one tenth of real time.
	dt := clamp((t-s.last)/1000, 0, 1)
	from := s.last
	s.now, s.last = t, t
	if s.demo && t >= s.demoNext {
		codes := []string{"KeyF", "KeyR", "KeyE", "KeyE", "KeyT", "KeyY", "KeyP", "KeyE"}
		for key := range s.down {
			s.keyUp(key, t)
		}
		if s.demoIndex < len(codes) {
			if s.settings.PrivacyMode {
				s.Input(CatInput{Kind: "privacyTap", Side: []string{"Left", "Right"}[s.demoIndex%2]}, now)
			} else {
				s.Input(CatInput{Kind: "keyDown", Code: codes[s.demoIndex]}, now)
			}
			s.demoIndex++
			s.demoNext = t + 180
		} else {
			s.demo = false
		}
	}
	for key, pressed := range s.down {
		if t-pressed > 1400 {
			s.keyUp(key, t)
		}
	}
	if s.mouseDown && t-s.mousePressedAt > 1400 {
		clear(s.buttons)
		s.mouseDown = false
	}
	if s.sleepAt < 0 && s.settings.SleepMinutes > 0 && t-s.lastInput > float64(s.settings.SleepMinutes)*60000 {
		s.sleepAt = t
		s.motionAt = min(t, s.lastInput+float64(s.settings.SleepMinutes)*60000)
	}
	asleep := s.sleepAt >= 0
	typing := t-s.lastKey < 3000
	hover := t-s.lastKey < 900
	mousing := t-s.lastMouse < 2200 && s.lastMouse > s.lastKey && !asleep
	s.wigX *= math.Exp(-dt * 5)
	s.wigZ *= math.Exp(-dt * 5)
	s.rate *= math.Exp(-dt * 1.2)
	s.thump *= math.Exp(-dt * 13)
	speed := 1.7 + min(1.4, s.rate*.14)
	if asleep {
		speed = .9
	}
	s.phase += dt * speed
	calm := !typing && !mousing && !asleep && !s.pet && t >= s.happyUntil && t-s.lastInput > 3500
	// Input already cancels an idle action in wake(). Explicit preview actions
	// must survive the quiet-period check used only to start random actions.
	if s.act != "" && (t > s.actUntil || asleep || typing || mousing || s.pet || t < s.happyUntil) {
		s.act = ""
	}
	if calm && s.settings.IdleActions && !s.reduceMotion && t > s.nextAct {
		pool := []string{"lookL", "lookR", "tilt", "ear", "ear", "lick", "lick", "groom", "groom", "loaf", "curl", "stretch", "yawn", "tail"}
		s.act = pool[s.rng.IntN(len(pool))]
		duration := map[string]float64{"ear": 420, "lick": 3200, "groom": 4600, "loaf": 5200, "curl": 5600}
		d := duration[s.act]
		if d == 0 {
			d = 1700
		}
		s.actUntil = t + d
		s.motionAt = min(t, s.nextAct)
		s.nextAct = t + s.random(7000, 15000)
	}
	// Breathing above keeps real time. Eased joints rest after a quiet 6 or
	// 2 FPS frame, so a new pose must start moving at its own start time;
	// applying the whole slow-frame gap made wake and idle actions jump first.
	move := dt
	if s.quiet {
		move = clamp((t-max(from, s.motionAt))/1000, 0, dt)
	}
	ease := func(k float64) float64 { return 1 - math.Exp(-move*k) }
	settling := false
	approach := func(value *float64, target, rate float64) {
		*value += (target - *value) * ease(rate)
		settling = settling || math.Abs(target-*value) > .002
	}
	target := 0.
	if mousing {
		target = 1
	}
	approach(&s.mouseLean, target, 6)
	for _, p := range []struct {
		name  string
		value *float64
		rate  float64
	}{{"loaf", &s.loaf, 4}, {"curl", &s.curl, 3.5}, {"stretch", &s.low, 5}} {
		target := 0.
		if s.act == p.name {
			target = 1
		}
		approach(p.value, target, p.rate)
	}
	for i := range s.keys {
		if !s.keys[i].down {
			s.keys[i].glow = max(0, s.keys[i].glow-dt*5)
		}
	}
	far, reach := 0., 0.
	for i, p := range s.paws {
		if p.held || t-p.tap < 260 {
			far = max(far, p.to.z)
		}
		if p.pos.z > .86 {
			reach += p.pos.x - float64(i*2-1)*.23
		}
	}
	if far > 0 {
		s.fwdGoal = clamp(.14+(far-.92)*.32, .14, .42)
	}
	target = 0
	if !asleep {
		if mousing {
			target = .2
		} else if hover {
			target = s.fwdGoal
		}
	}
	approach(&s.fwd, target, 7)
	approach(&s.sx, clamp(reach*.13, -.2, .2)-s.dir()*s.mouseLean*.24, 9)
	target = 0
	if asleep || s.act == "loaf" || s.act == "curl" {
		target = 1
	}
	approach(&s.tailDown, target, 2.6)
	look := clamp(s.lastGaze/(s.layout.Units*.18/2), -1, 1)
	looking := typing && t-s.lastKey < 1000
	turn, nod, tilt := 0., 0., 0.
	if asleep {
		nod, tilt = .5, .16
	} else if s.pet || t < s.happyUntil {
		nod, tilt = -.12, s.petSide*.1+math.Sin(t/330)*.06
	} else if mousing {
		turn, nod = -.36*s.dir(), .22
		if s.pointer {
			turn, nod = clamp(s.px*.5, -.4, .4), clamp(s.py*.5, -.28, .4)
		}
	} else if looking {
		turn, nod = look*.3, .3
	} else if s.pointer {
		turn, nod = clamp(s.px, -1, 1)*.22, clamp(s.py*.2, -.16, .2)
	}
	switch s.act {
	case "lookL":
		turn = -.45
	case "lookR":
		turn = .45
	case "tilt":
		tilt = .2
	case "groom":
		turn, nod, tilt = .48+math.Sin(t/180)*.05, .3+math.Sin(t/150)*.08, -.28
	case "curl":
		turn, nod, tilt = -.14, .2, .1
	case "loaf":
		turn, nod = .1, .1
	case "lick":
		nod, tilt = .34+math.Sin(t/140)*.09, -.12
	case "stretch":
		nod = -.18
	case "yawn":
		nod = -.3 * s.yawn()
	}
	approach(&s.turn, turn, 7)
	approach(&s.nod, nod, 6)
	approach(&s.tilt, tilt, 5)
	if t > s.blinkAt {
		s.blinkUntil = t + 130
		s.blinkAt = t + s.random(2600, 5600)
	}
	lid := 0.
	if asleep || t < s.blinkUntil || s.pet || t < s.happyUntil || s.act == "groom" || s.act == "lick" || s.act == "stretch" || s.yawn() > .25 {
		lid = 1
	} else if s.act == "curl" {
		lid = .32
	} else if s.act == "loaf" {
		lid = .22
	}
	rate := 16.
	if lid > s.lid {
		rate = 34
	}
	approach(&s.lid, lid, rate)
	gx, gy := 0., 0.
	if mousing {
		gx, gy = -.8*s.dir(), 1
	}
	if s.pointer {
		gx, gy = clamp(s.px*1.2, -1, 1), clamp(s.py*1.3, -1, 1)
	}
	if looking {
		gx, gy = look*.5, 1
	}
	approach(&s.gazeX, gx, 9)
	approach(&s.gazeY, gy, 9)
	for i := range s.paws {
		p := &s.paws[i]
		since := t - p.tap
		sign := float64(i*2 - 1)
		if since < 76 {
			k := 1 - math.Pow(1-min(1, since/60), 3)
			p.pos = p.from.lerp(p.to, k)
			top := max(p.from.y, p.to.y+.7)
			if since < 30 {
				p.pos.y = mix(p.from.y, top, since/30)
			} else {
				p.pos.y = mix(top, p.to.y-.03, math.Pow((since-30)/46, 2))
			}
		} else {
			if !p.landed {
				s.land(i, t)
			}
			goal, speed := v3(sign*.23, .11, .76), 9.
			switch {
			case p.held:
				goal = p.to
				goal.y -= .04
				speed = 30
			case i == s.mousePaw() && t-s.lastMouse < 1600 && !asleep:
				goal = s.mousePosition().add(v3(0, .3, .02))
				if s.mouseDown {
					goal.y -= .05
				}
				speed = 16
			case s.act == "lick" && i == 1:
				goal = s.headCenter().add(v3(.06, -.5*.86-math.Sin(t/140)*.06, .66*.86))
				speed = 12
			case s.act == "groom" && i == 1:
				goal = v3(.48*.86, 1.38*.98+math.Sin(t/170)*.035, .68)
				speed = 10
			case s.loaf > .03 || s.curl > .03:
				goal = v3(sign*.1, .18, .48+.08*s.curl)
				speed = 8
			case s.act == "stretch":
				goal.z += .85
				speed = 8
			case hover:
				goal = v3(sign*.46, 1.1*.98, .9+s.fwd*.6)
				speed = 20
			}
			p.pos = p.pos.lerp(goal, ease(speed))
			settling = settling || goal.sub(p.pos).length() > .002
		}
	}
	labels := s.labels[:0]
	for _, l := range s.labels {
		if t-l.born < 780 && (l.gone == 0 || t-l.gone < 240) {
			labels = append(labels, l)
		}
	}
	s.labels = labels
	// Keep the full frame budget through both an action and its return pose.
	// Once all visible joints settle, ambient breathing can use the quiet rate.
	s.busy = settling || s.act != "" || (asleep && t-s.sleepAt < 900) || (!asleep && (typing || mousing || s.pet || t < s.happyUntil || t-s.wokeAt < 900 || len(s.labels) > 0))
	s.quiet = !s.busy
}

func (s *NativeScene) yawn() float64 {
	if s.act != "yawn" {
		return 0
	}
	return math.Pow(math.Sin(clamp(1-(s.actUntil-s.now)/1900, 0, 1)*math.Pi), .7)
}
func (s *NativeScene) headCenter() vec3 {
	x := 0.
	if s.act == "groom" {
		x = .04
	}
	if s.act == "curl" {
		x = -.05
	}
	breath := math.Sin(s.phase)
	if s.reduceMotion {
		breath = 0
	}
	y := (2.3*.98+.02)*(1-.32*s.loaf-.22*s.curl-.16*s.low) + breath*.018 - s.thump*.02
	if s.sleepAt >= 0 {
		y -= .14
	}
	return v3(x+s.sx*y, y*(1-s.fwd*s.fwd*.35), .18+s.fwd*y-s.fwd*.5+.22*s.loaf+.3*s.curl)
}

type nativeCamera struct {
	eye, right, up, forward vec3
	width, height, focal    float64
}

func makeNativeCamera(width, height int, angle float64) nativeCamera {
	eye := v3(math.Sin(angle)*10.2, 5, math.Cos(angle)*10.2+(1-math.Cos(angle))*.45)
	forward := v3(0, 1.35, .45).sub(eye).unit()
	right := forward.cross(v3(0, 1, 0)).unit()
	up := right.cross(forward).unit()
	fov := 31.
	if width < height {
		fov = 38
	}
	return nativeCamera{eye, right, up, forward, float64(width), float64(height), float64(height) / 2 / math.Tan(fov*math.Pi/360)}
}
func (c nativeCamera) project(p vec3) nativeVertex {
	p = p.sub(c.eye)
	z := p.dot(c.forward)
	return nativeVertex{X: float32(c.width/2 + p.dot(c.right)*c.focal/z), Y: float32(c.height/2 - p.dot(c.up)*c.focal/z), Z: float32(1 / z)}
}
