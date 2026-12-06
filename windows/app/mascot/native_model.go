package mascot

import (
	"image/color"
	"math"
)

// Model proportions and pose equations are ported from 7paws v0.6.0 (MIT),
// 459fdb11000a060b0adc430065737555f91ba139. Geometry stays three-dimensional:
// live palettes, markings, gaze and paw positions are not baked into sprites.
var bodyMesh = func() modelMesh {
	w := profile([][2]float64{{0, .86}, {.07, .9}, {.3, 1}, {.62, 1.03}, {.95, .93}, {1.3, .75}, {1.6, .58}, {1.85, .47}, {2.02, .41}, {2.5, .37}})
	front := profile([][2]float64{{0, .4}, {.07, .43}, {.3, .5}, {.6, .54}, {.95, .52}, {1.3, .48}, {1.6, .46}, {1.9, .42}, {2.02, .4}, {2.5, .36}})
	back := profile([][2]float64{{0, -1.14}, {.07, -1.19}, {.3, -1.32}, {.6, -1.38}, {.95, -1.24}, {1.3, -1}, {1.6, -.76}, {1.9, -.56}, {2.02, -.5}, {2.5, -.44}})
	return parametric(36, 28, func(u, v float64) vec3 {
		y, a := v*2.5, u*2*math.Pi
		close := math.Sqrt(1 - math.Pow(1-min(1, y/.12), 2))
		f := (1 + .31*smooth(1.15, 1.95, y)) * (1 + .15*smooth(.55, 1.4, y)*(1-smooth(1.6, 2.25, y))) * (1 + .34*smooth(1.72, 2.2, y))
		g := 1 + (f/(1+.34*smooth(1.72, 2.2, y))-1)*.3
		top := 1 - .8*smooth(2.17, 2.46, y)
		return v3(math.Cos(a)*w(y)*f*close*top, y, (front(y)+back(y))/2+.1*(1-top)+math.Sin(a)*(front(y)-back(y))/2*g*close*top)
	})
}()
var earRadius = profile([][2]float64{{0, .3}, {.12, .285}, {.32, .22}, {.48, .13}, {.56, .062}, {.588, 0}})
var earMesh = parametric(24, 20, func(u, v float64) vec3 {
	y := v * .588
	r := max(0, earRadius(y))
	a := u * 2 * math.Pi
	return v3(math.Sin(a)*r, y, math.Cos(a)*r*.5)
})
var earInner = parametric(16, 20, func(u, v float64) vec3 {
	y := mix(.1, .47, v)
	r := earRadius(y)
	a := (u - .5) * 2 * .72 * math.Sqrt(max(0, 1-math.Pow(v, 5))) * (.72 + .28*min(1, v*6))
	return v3(r*math.Sin(a), y, r*math.Cos(a)*.5+.007)
})
var tailUp = []vec3{{.3, .36, -.75}, {.82, .2, -.64}, {1.16, .3, -.5}, {1.3, .58, -.42}, {1.46, .8, -.37}, {1.66, .87, -.35}}
var tailDown = []vec3{{.3, .36, -.75}, {.84, .15, -.62}, {1.22, .12, -.42}, {1.44, .12, -.1}, {1.46, .12, .26}, {1.3, .12, .52}}

func orColor(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}
func scaleVec(p, scale vec3) vec3 { return v3(p.x*scale.x, p.y*scale.y, p.z*scale.z) }

// slab retains the rounded corners and physical thickness of the upstream
// keyboard. Its triangles are cached per layout, not rebuilt per keystroke.
func slab(width, depth, radius, height float64) modelMesh {
	const steps = 6
	points := make([]vec3, 0, 28)
	for corner := 0; corner < 4; corner++ {
		cx, cz := width/2-radius, depth/2-radius
		if corner == 1 || corner == 2 {
			cx = -cx
		}
		if corner >= 2 {
			cz = -cz
		}
		for i := 0; i <= steps; i++ {
			a := float64(corner)*math.Pi/2 + float64(i)/steps*math.Pi/2
			points = append(points, v3(cx+radius*math.Cos(a), 0, cz+radius*math.Sin(a)))
		}
	}
	m := modelMesh{}
	for _, y := range []float64{0, height} {
		for _, p := range points {
			p.y = y
			m.vertices = append(m.vertices, modelVertex{p: p})
		}
	}
	n := len(points)
	for i := range n {
		j := (i + 1) % n
		m.indices = append(m.indices, [3]int{i, j, n + i}, [3]int{j, n + j, n + i})
		if i > 0 && i < n-1 {
			m.indices = append(m.indices, [3]int{n, n + i, n + i + 1}, [3]int{0, i + 1, i})
		}
	}
	return m
}

func (s *NativeScene) slab(width, depth, radius, height float64) modelMesh {
	key := [4]float64{width, depth, radius, height}
	if mesh, ok := s.slabs[key]; ok {
		return mesh
	}
	mesh := slab(width, depth, radius, height)
	s.slabs[key] = mesh
	return mesh
}

func (s *NativeScene) model(width, height int) []nativeTriangle {
	s.camera = makeNativeCamera(width, height, s.spin)
	s.triangles = s.triangles[:0]
	s.strokes = s.strokes[:0]
	s.strokePts = s.strokePts[:0]
	for i := range s.regions {
		s.regions[i] = [4]float64{1, 1, 0, 0}
	}
	c := s.coat
	white := color.NRGBA{255, 255, 255, 255}
	breath := math.Sin(s.phase)
	if s.reduceMotion {
		breath = 0
	}
	// add projects one mesh and records the exact displayed hit bounds. keep
	// is the screen winding of the triangles to draw: closed meshes skip the
	// faces turned away, about half of the triangles, and back shells, the
	// thin dark borders around paws and the mouse, keep only those. Tubes,
	// open where they join the body, draw both sides (0).
	add := func(mesh modelMesh, transform func(vec3) vec3, tint color.NRGBA, texture int, group int, keep float32) {
		if cap(s.projected) < len(mesh.vertices) {
			s.projected = make([]nativeVertex, len(mesh.vertices))
			s.world = make([]vec3, len(mesh.vertices))
		}
		vertices := s.projected[:len(mesh.vertices)]
		world := s.world[:len(mesh.vertices)]
		for i, v := range mesh.vertices {
			world[i] = transform(v.p)
			vertices[i] = s.camera.project(world[i])
			if texture >= 0 {
				vertices[i].U = float32((v.u + float64(texture)) / 2)
				vertices[i].V = float32(1 - v.v)
			}
			p := vertices[i]
			r := &s.regions[group]
			x, y := float64(p.X)/float64(width), float64(p.Y)/float64(height)
			r[0] = min(r[0], x)
			r[1] = min(r[1], y)
			r[2] = max(r[2], x)
			r[3] = max(r[3], y)
		}
		for _, ix := range mesh.indices {
			if keep != 0 {
				a, b, d := vertices[ix[0]], vertices[ix[1]], vertices[ix[2]]
				if edge(a.X, a.Y, b.X, b.Y, d.X, d.Y)*keep < 0 {
					continue
				}
			}
			s.triangles = append(s.triangles, nativeTriangle{V: [3]nativeVertex{vertices[ix[0]], vertices[ix[1]], vertices[ix[2]]}, Color: tint, Texture: texture >= 0})
		}
	}
	ball := func(at, size vec3, tint string, group int, back bool, parent func(vec3) vec3) {
		keep := float32(1)
		if back {
			keep = -1
		}
		add(unitSphere, func(p vec3) vec3 {
			p = scaleVec(p, size).add(at)
			if parent != nil {
				p = parent(p)
			}
			return p
		}, hexColor(tint), -1, group, keep)
	}
	cat := func(p vec3) vec3 { return p.add(v3(0, 0, .08)) }
	upper := func(p vec3) vec3 { return v3(p.x+s.sx*p.y, p.y*(1-s.fwd*s.fwd*.35), p.z+s.fwd*p.y+.08) }
	squat := 1 - .3*s.loaf - .2*s.curl - .16*s.low
	bodyScale := v3(.86*(1+.1*s.loaf+.18*s.curl+breath*(.012+.012*s.loaf)), .98*squat*(1+breath*.012-s.thump*.012), 1+.08*s.loaf+.16*s.curl+breath*.02)
	add(bodyMesh, func(p vec3) vec3 { return upper(scaleVec(p, bodyScale)) }, white, 0, 1, -1)
	for _, sign := range []float64{-1, 1} {
		at := v3(sign*.6*.86*(1-.12*s.loaf-.28*s.curl), .1, .25-.22*s.loaf-.12*s.curl)
		ball(at.add(v3(0, -.012, .022)), v3(.216, .118, .325).mul(.89), c.Line, 1, true, cat)
		ball(at, v3(.2, .11, .31).mul(.89), c.Patch, 1, false, cat)
	}
	points := make([]vec3, len(tailUp))
	wag := 0.
	if s.act == "tail" {
		wag = math.Sin(s.now/85) * math.Sin(clamp(1-(s.actUntil-s.now)/1400, 0, 1)*math.Pi)
	}
	for i := range points {
		points[i] = tailUp[i].lerp(tailDown[i], smooth(0, 1, s.tailDown))
		tip := max(0, float64(i-3)/2)
		points[i].x += wag * .22 * tip * tip
		points[i].y += math.Abs(wag) * .05 * tip
	}
	tail := s.tube(func(t float64) vec3 { return catmull(points, t) }, func(t float64) float64 { return .16 * .73 * (1 + .7*math.Pow(1-smooth(0, .16, t), 2)) }, v3(0, 0, 1))
	tailRotation := rotation(0, 0, math.Sin(s.now/900)*.05*(1-s.tailDown))
	add(tail, func(p vec3) vec3 { return cat(tailRotation(p)) }, hexColor(orColor(c.Tail, c.Fur)), -1, 2, 0)
	headAt := s.headCenter()
	headRotation := rotation(s.nod+s.thump*.05, s.turn, s.tilt)
	head := func(p vec3) vec3 { return headRotation(scaleVec(p, v3(.86*.94, .86*1.01, .86))).add(headAt) }
	add(unitSphere, func(p vec3) vec3 { return head(scaleVec(p, v3(.86, .66, .7))) }, white, 1, 0, 1)
	flick := 0.
	if s.act == "ear" {
		flick = math.Sin((s.actUntil-s.now)/420*math.Pi*2) * .28
	}
	for _, sign := range []float64{-1, 1} {
		ear := func(p vec3) vec3 {
			angle := -sign * .24
			if sign < 0 {
				angle += flick
			} else {
				angle -= flick * .5
			}
			return head(p.mul(1.05).rotate(0, 0, angle).add(v3(sign*.46*.95, .3, -.04)))
		}
		add(earMesh, ear, hexColor(orColor(c.Ear, c.Fur)), -1, 0, 1)
		add(earInner, ear, hexColor(c.Inner), -1, 0, 1)
	}
	patch := func(cx, cy, rx, ry, turn, lift float64, tint string) {
		cz := .7 * math.Sqrt(max(.03, 1-math.Pow(cx/.86, 2)-math.Pow(cy/.66, 2)))
		ax, az := 1., -(cx/(.86*.86))/(cz/(.7*.7))
		n := math.Hypot(ax, az)
		ax /= n
		az /= n
		by, bz := 1., -(cy/(.66*.66))/(cz/(.7*.7))
		n = math.Hypot(by, bz)
		by /= n
		bz /= n
		mesh := s.parametric(20, 4, func(u, v float64) vec3 {
			a := u * 2 * math.Pi
			x, y := math.Cos(a)*rx*v, math.Sin(a)*ry*v
			lx, ly := x*math.Cos(turn)-y*math.Sin(turn), x*math.Sin(turn)+y*math.Cos(turn)
			p := v3(cx+ax*lx, cy+by*ly, cz+az*lx+bz*ly)
			k := 1 / math.Sqrt(math.Pow(p.x/.86, 2)+math.Pow(p.y/.66, 2)+math.Pow(p.z/.7, 2))
			p = p.mul(k)
			normal := v3(p.x/(.86*.86), p.y/(.66*.66), p.z/(.7*.7)).unit()
			return p.add(normal.mul(lift))
		})
		add(mesh, head, hexColor(tint), -1, 0, -1)
	}
	for _, x := range []float64{-.2, 0, .2} {
		patch(x*.8, .5-math.Abs(x)*.25, .04, .09, 0, .006, c.Stripe)
	}
	er, iry, ex, ey := .205*1.2, .205*1.2*.74, .37*.9, .31
	for _, sign := range []float64{-1, 1} {
		shut := s.lid > .7
		h := iry * mix(1, .3, smooth(0, .8, s.lid))
		eyc := ey + (h*.7-iry)*smooth(.35, .7, s.lid)
		tint := c.Eye
		if sign > 0 {
			tint = orColor(c.Eye2, c.Eye)
		}
		r := er
		if shut {
			tint = orColor(c.Shut, c.Line)
			if c.Shut == "" && coatLuma(c.Fur) < .16 {
				tint = c.Eye
			}
			r *= .92
		}
		patch(sign*ex, eyc, r, h, -sign*.08, .008, tint)
		if s.lid < .45 {
			prx := er * .3
			dx := clamp(s.gazeX*er*.42, -(er*.9 - prx), er*.9-prx)
			room := h * math.Sqrt(max(0, 1-math.Pow((math.Abs(dx)+prx*.7)/er, 2)))
			pry := min(er*.62, room*.68)
			dy := clamp(-s.gazeY*iry*.34, -(room - pry), room-pry)
			patch(sign*ex+dx, eyc+dy, prx, pry, -sign*.04, .013, "#0b0b0b")
		}
		if shut {
			patch(sign*ex, eyc+h*.6, er*1.08, h, -sign*.08, .018, orColor(c.Lid, c.Fur))
		}
	}
	if yawn := s.yawn(); yawn > .04 {
		patch(0, -.29-.05*yawn, .03+.085*yawn, .01+.14*yawn, 0, .012, "#d8667c")
	}
	if s.act == "lick" || s.act == "groom" {
		k := math.Sin(s.now / 140)
		ball(v3(.02, -.38-.05*k, .6), v3(.06, .085+.03*k, .04), "#f08a98", 0, false, head)
	}
	for _, sign := range []float64{-1, 1} {
		for i := 0; i < 3; i++ {
			x, y := sign*.4, .31*.35-.2+.08-float64(i)*.085
			z := .7 * math.Sqrt(max(.03, 1-math.Pow(x/.86, 2)-math.Pow(y/.66, 2)))
			const steps = 16
			start := len(s.strokePts)
			worldRadius := 0.008 * 0.78 * 0.86
			for k := 0; k <= steps; k++ {
				t := float64(k) / steps
				local := quadratic(vec3{}, v3(sign*.24, .005, 0), v3(sign*.44, -.075, 0), t)
				wp := head(local.mul(.78).rotate(0, -sign*.52, sign*(.2-float64(i)*.2)).add(v3(x, y, z+.008)))
				p := s.camera.project(wp)
				r := &s.regions[0]
				rx, ry := float64(p.X)/float64(width), float64(p.Y)/float64(height)
				r[0] = min(r[0], rx)
				r[1] = min(r[1], ry)
				r[2] = max(r[2], rx)
				r[3] = max(r[3], ry)
				s.strokePts = append(s.strokePts, nativeStrokePoint{
					X:      p.X,
					Y:      p.Y,
					Z:      p.Z,
					Radius: float32(worldRadius*s.camera.focal) * p.Z,
					T:      float32(t),
				})
			}
			s.strokes = append(s.strokes, nativeStroke{
				Points:     s.strokePts[start : start+steps+1],
				InnerColor: hexColor(c.Whisker),
				OuterColor: hexColor(orColor(c.WhiskerOut, c.Line)),
				SplitT:     0.5,
			})
		}
	}
	for i, p := range s.paws {
		sign := float64(i*2 - 1)
		shoulder := upper(v3(sign*.25, 1.5*.98, .19))
		shoulder.y *= squat
		tip := p.pos.add(v3(0, .05*.89, -.1*.89))
		dx, dz, drop := tip.x-shoulder.x, tip.z-shoulder.z, shoulder.y-tip.y
		slack := clamp(1-drop/1.25, 0, 1)
		far := math.Hypot(dx, dz)
		control := v3(shoulder.x+dx*.5+sign*(.1*slack+.04*far), tip.y+drop*(.5-.35*slack)+.16*far, shoulder.z+dz*.5+.08+.45*slack+.1*far)
		out, lifted := smooth(.6, 1, far), smooth(.25, .7, p.pos.y)
		control.z = mix(max(control.z, tip.z+.32), control.z, max(out, lifted))
		rim := mix(.03, .013, max(out, lifted))
		path := func(t float64) vec3 { return quadratic(shoulder, control, tip, t) }
		for shell := 0; shell < 2; shell++ {
			radius := func(t float64) float64 {
				r := .16 * .97 * mix(1.6, .8, smooth(0, .8, t))
				if shell == 0 {
					r += rim * smooth(.3, .6, t)
				}
				return r
			}
			limb := s.tube(path, radius, v3(1, 0, 0))
			tint := c.Fur
			if shell == 0 {
				tint = c.Line
			}
			begin := len(s.triangles)
			keep := float32(0)
			if shell == 0 {
				keep = -1
			}
			add(limb, func(v vec3) vec3 { return v }, hexColor(tint), -1, 1, keep)
			if shell == 1 && c.Leg != "" {
				base, end := hexColor(c.Fur), hexColor(c.Leg)
				for j := begin; j < len(s.triangles); j++ {
					ix := limb.indices[j-begin]
					v := (limb.vertices[ix[0]].v + limb.vertices[ix[1]].v + limb.vertices[ix[2]].v) / 3
					s.triangles[j].Color = blendColor(base, end, smooth(.38, .62, v))
				}
			}
		}
		ball(shoulder, v3(1, 1, 1).mul(.16*.97*1.6*1.02), c.Fur, 1, false, nil)
		ball(p.pos.add(v3(0, -.012-.024*lifted, .022*(1-lifted))), v3(.216-.01*lifted, .118, .325-.01*lifted).mul(.89), c.Line, 1, true, nil)
		ball(p.pos, v3(.2, .11, .31).mul(.89), c.Patch, 1, false, nil)
	}
	center := (.2825 + (7.5-s.layout.Units/2)*.18) * s.dir()
	add(s.slab(s.layout.Units*.18+.2, s.layout.Rows*.18+.2, .11, .1), func(p vec3) vec3 { return p.add(v3(center, 0, .92+s.layout.Rows/2*.18)) }, hexColor("#22231f"), -1, 3, -1)
	for _, k := range s.keys {
		at := k.at
		at.y -= .045
		if k.down {
			at.y -= .045
		}
		tint := "#fbfbf3"
		if k.spec.Accent == "accent" || k.spec.Accent == "" && (k.spec.Code == "Enter" || k.spec.Code == "Backquote") {
			tint = "#f2b25c"
		} else if k.spec.Accent == "mod" || k.spec.Accent == "" && ((k.spec.Width > 1 && k.spec.Code != "Space") || len(k.spec.Code) >= 3 && (k.spec.Code[:3] == "Alt" || k.spec.Code[:3] == "Met" || k.spec.Code[:3] == "Con")) {
			tint = "#e3dfce"
		}
		col := blendColor(hexColor(tint), hexColor(c.Eye), k.glow)
		add(s.slab(k.spec.Width*.18-.03, k.spec.Height*.18-.03, .035, .09), func(p vec3) vec3 { return p.add(at) }, col, -1, 3, -1)
	}
	mpos := s.mousePosition()
	wheelK := max(0, 1-(s.now-s.wheelAt)/260)
	wheel := 0.
	if wheelK > 0 {
		wheel = math.Sin((1 - wheelK) * math.Pi)
	}
	mouse := func(p vec3) vec3 { return p.rotate(-s.wheelDir*.07*wheel, 0, 0).add(mpos) }
	ball(v3(0, .1, 0), v3(.3*.77, .3*.47, .3*1.27), "#1c1d1a", 4, true, mouse)
	mcolor := "#fbfbf3"
	if s.mouseDown {
		mcolor = c.Eye
	}
	ball(v3(0, .1, 0), v3(.3*.7, .3*.42, .3*1.2), mcolor, 4, false, mouse)
	ball(v3(0, .215, .24), v3(.009, .01, .08), "#1c1d1a", 4, false, mouse)
	ball(v3(0, .222-.006*wheel, .16+s.wheelDir*.022*wheel), v3(.02, .015, .045), "#f2b25c", 4, false, mouse)
	for i, r := range s.regions {
		x, y := clamp(r[0]-.012, 0, 1), clamp(r[1]-.012, 0, 1)
		s.regions[i] = [4]float64{x, y, clamp(r[2]+.012, 0, 1) - x, clamp(r[3]+.012, 0, 1) - y}
	}
	return s.triangles
}
