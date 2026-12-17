package mascot

import (
	"image"
	"image/color"
	"math"
)

const (
	gpuMeshBody     uint8 = 0
	gpuMeshSphere   uint8 = 1
	gpuMeshEar      uint8 = 2
	gpuMeshEarInner uint8 = 3

	gpuMaxKeys = 128
)

// gpuVertex matches the D3D11 input layout (28 bytes).
type gpuVertex struct {
	X, Y, Z float32
	U, V    float32
	Color   uint32 // RGBA8_UNORM (R in low byte)
	KeyIdx  int32  // -1 for ordinary geometry, >= 0 for keyboard keycap
}

// gpuDrawItem describes one draw of a static GPU mesh (sphere, ear, etc.).
type gpuDrawItem struct {
	mesh    uint8
	cull    int8 // +1 keep CCW (CullFront), -1 keep CW (CullBack), 0 both (CullNone)
	texHalf float32
	mat     [12]float32 // 3x4 row-major affine matrix
	color   [4]float32
}

// gpuDynDraw describes a contiguous index range in nativeGPUFrame.dynIndices.
type gpuDynDraw struct {
	indexStart uint32
	indexCount uint32
	cull       int8
}

// gpuKeySpec holds immutable key geometry for building the static keyboard GPU mesh.
type gpuKeySpec struct {
	width  float64
	height float64
	at     vec3
}

// gpuKeyDraw matches float4 keyData[128] in the scene vertex shader.
type gpuKeyDraw struct {
	OffsetY float32
	R, G, B float32
}

// nativeGPUFrame carries compact scene state from the UI thread to the GPU
// render worker without projecting static meshes on the CPU.
type nativeGPUFrame struct {
	camera     nativeCamera
	bodyScale  [3]float32
	sx, fwd    float32
	draws      []gpuDrawItem
	dynVerts   []gpuVertex
	dynIndices []uint32
	dynDraws   []gpuDynDraw
	layoutRev  uint64
	layout     nativeLayout
	leftMouse  bool
	keySpecs   []gpuKeySpec
	keys       []gpuKeyDraw
	strokes    []nativeStroke
	strokePts  []nativeStrokePoint
	texture    *image.NRGBA
	textureRev uint64
}

type mat34 [12]float64

func mat34Identity() mat34 {
	return mat34{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
	}
}

func mat34Translate(t vec3) mat34 {
	return mat34{
		1, 0, 0, t.x,
		0, 1, 0, t.y,
		0, 0, 1, t.z,
	}
}

func mat34Scale(s vec3) mat34 {
	return mat34{
		s.x, 0, 0, 0,
		0, s.y, 0, 0,
		0, 0, s.z, 0,
	}
}

func mat34Mul(a, b mat34) mat34 {
	return mat34{
		a[0]*b[0] + a[1]*b[4] + a[2]*b[8],
		a[0]*b[1] + a[1]*b[5] + a[2]*b[9],
		a[0]*b[2] + a[1]*b[6] + a[2]*b[10],
		a[0]*b[3] + a[1]*b[7] + a[2]*b[11] + a[3],

		a[4]*b[0] + a[5]*b[4] + a[6]*b[8],
		a[4]*b[1] + a[5]*b[5] + a[6]*b[9],
		a[4]*b[2] + a[5]*b[6] + a[6]*b[10],
		a[4]*b[3] + a[5]*b[7] + a[6]*b[11] + a[7],

		a[8]*b[0] + a[9]*b[4] + a[10]*b[8],
		a[8]*b[1] + a[9]*b[5] + a[10]*b[9],
		a[8]*b[2] + a[9]*b[6] + a[10]*b[10],
		a[8]*b[3] + a[9]*b[7] + a[10]*b[11] + a[11],
	}
}

// mat34RotateXYZ matches vec3.rotate (Rz applied first, then Ry, then Rx).
func mat34RotateXYZ(rx, ry, rz float64) mat34 {
	cz, sz := math.Cos(rz), math.Sin(rz)
	cy, sy := math.Cos(ry), math.Sin(ry)
	cx, sx := math.Cos(rx), math.Sin(rx)
	mZ := mat34{cz, -sz, 0, 0, sz, cz, 0, 0, 0, 0, 1, 0}
	mY := mat34{cy, 0, sy, 0, 0, 1, 0, 0, -sy, 0, cy, 0}
	mX := mat34{1, 0, 0, 0, 0, cx, -sx, 0, 0, sx, cx, 0}
	return mat34Mul(mX, mat34Mul(mY, mZ))
}

func (m mat34) apply(p vec3) vec3 {
	return v3(
		m[0]*p.x+m[1]*p.y+m[2]*p.z+m[3],
		m[4]*p.x+m[5]*p.y+m[6]*p.z+m[7],
		m[8]*p.x+m[9]*p.y+m[10]*p.z+m[11],
	)
}

func (m mat34) toFloat32() [12]float32 {
	var out [12]float32
	for i := range m {
		out[i] = float32(m[i])
	}
	return out
}

func packNRGBA(c color.NRGBA) uint32 {
	return uint32(c.R) | uint32(c.G)<<8 | uint32(c.B)<<16 | uint32(c.A)<<24
}

func colorFloat4(c color.NRGBA) [4]float32 {
	return [4]float32{
		float32(c.R) / 255,
		float32(c.G) / 255,
		float32(c.B) / 255,
		float32(c.A) / 255,
	}
}

func sampleMeshPoints(m modelMesh, target int) []vec3 {
	n := len(m.vertices)
	if n == 0 {
		return nil
	}
	if n <= target {
		pts := make([]vec3, n)
		for i, v := range m.vertices {
			pts[i] = v.p
		}
		return pts
	}
	// Always include the 6 actual extreme vertices of the mesh plus evenly strided points.
	minX, maxX, minY, maxY, minZ, maxZ := 0, 0, 0, 0, 0, 0
	for i, v := range m.vertices[1:] {
		idx := i + 1
		if v.p.x < m.vertices[minX].p.x {
			minX = idx
		}
		if v.p.x > m.vertices[maxX].p.x {
			maxX = idx
		}
		if v.p.y < m.vertices[minY].p.y {
			minY = idx
		}
		if v.p.y > m.vertices[maxY].p.y {
			maxY = idx
		}
		if v.p.z < m.vertices[minZ].p.z {
			minZ = idx
		}
		if v.p.z > m.vertices[maxZ].p.z {
			maxZ = idx
		}
	}
	pts := make([]vec3, 0, target+6)
	pts = append(pts,
		m.vertices[minX].p, m.vertices[maxX].p,
		m.vertices[minY].p, m.vertices[maxY].p,
		m.vertices[minZ].p, m.vertices[maxZ].p,
	)
	step := max(1, n/target)
	for i := 0; i < n; i += step {
		pts = append(pts, m.vertices[i].p)
	}
	return pts
}

var (
	bodyMeshSamples   = sampleMeshPoints(bodyMesh, 64)
	unitSphereSamples = sampleMeshPoints(unitSphere, 32)
	earMeshSamples    = sampleMeshPoints(earMesh, 24)
)

// buildGPUFrame extracts compact GPU draw commands, dynamic vertices, whiskers
// and hit regions for the current pose without projecting static meshes on CPU.
func (s *NativeScene) buildGPUFrame(width, height int, out *nativeGPUFrame) {
	s.camera = makeNativeCamera(width, height, s.spin)
	out.camera = s.camera
	out.draws = out.draws[:0]
	out.dynVerts = out.dynVerts[:0]
	out.dynIndices = out.dynIndices[:0]
	out.dynDraws = out.dynDraws[:0]
	out.keys = out.keys[:0]
	out.strokes = out.strokes[:0]
	out.strokePts = out.strokePts[:0]
	out.texture = s.texture
	out.textureRev = s.textureRev
	out.layoutRev = s.layoutRev
	out.layout = s.layout
	out.leftMouse = s.settings.LeftMouse
	out.keySpecs = s.keySpecs

	for i := range s.regions {
		s.regions[i] = [4]float64{1, 1, 0, 0}
	}
	invW, invH := 1.0/float64(width), 1.0/float64(height)
	includePoint := func(group int, wp vec3) {
		p := s.camera.project(wp)
		r := &s.regions[group]
		x, y := float64(p.X)*invW, float64(p.Y)*invH
		r[0] = min(r[0], x)
		r[1] = min(r[1], y)
		r[2] = max(r[2], x)
		r[3] = max(r[3], y)
	}
	includeSamples := func(group int, pts []vec3, transform func(vec3) vec3) {
		for _, p := range pts {
			if transform != nil {
				p = transform(p)
			}
			includePoint(group, p)
		}
	}
	includeBox := func(group int, lo, hi vec3, transform func(vec3) vec3) {
		xs := [2]float64{lo.x, hi.x}
		ys := [2]float64{lo.y, hi.y}
		zs := [2]float64{lo.z, hi.z}
		for _, x := range xs {
			for _, y := range ys {
				for _, z := range zs {
					p := v3(x, y, z)
					if transform != nil {
						p = transform(p)
					}
					includePoint(group, p)
				}
			}
		}
	}

	c := s.coat
	white := [4]float32{1, 1, 1, 1}
	breath := math.Sin(s.phase)
	if s.reduceMotion {
		breath = 0
	}

	catMat := mat34Translate(v3(0, 0, .08))
	upper := func(p vec3) vec3 { return v3(p.x+s.sx*p.y, p.y*(1-s.fwd*s.fwd*.35), p.z+s.fwd*p.y+.08) }
	squat := 1 - .3*s.loaf - .2*s.curl - .16*s.low
	bodyScale := v3(
		.86*(1+.1*s.loaf+.18*s.curl+breath*(.012+.012*s.loaf)),
		.98*squat*(1+breath*.012-s.thump*.012),
		1+.08*s.loaf+.16*s.curl+breath*.02,
	)
	out.bodyScale = [3]float32{float32(bodyScale.x), float32(bodyScale.y), float32(bodyScale.z)}
	out.sx = float32(s.sx)
	out.fwd = float32(s.fwd)
	includeSamples(1, bodyMeshSamples, func(p vec3) vec3 { return upper(scaleVec(p, bodyScale)) })

	addBall := func(at, size vec3, tint string, group int, back bool, parent *mat34) {
		cull := int8(1)
		if back {
			cull = -1
		}
		m := mat34Mul(mat34Translate(at), mat34Scale(size))
		if parent != nil {
			m = mat34Mul(*parent, m)
		}
		out.draws = append(out.draws, gpuDrawItem{
			mesh:    gpuMeshSphere,
			cull:    cull,
			texHalf: -1,
			mat:     m.toFloat32(),
			color:   colorFloat4(hexColor(tint)),
		})
		includeSamples(group, unitSphereSamples, m.apply)
	}

	// Hind paws
	for _, sign := range []float64{-1, 1} {
		at := v3(sign*.6*.86*(1-.12*s.loaf-.28*s.curl), .1, .25-.22*s.loaf-.12*s.curl)
		addBall(at.add(v3(0, -.012, .022)), v3(.216, .118, .325).mul(.89), c.Line, 1, true, &catMat)
		addBall(at, v3(.2, .11, .31).mul(.89), c.Patch, 1, false, &catMat)
	}

	// Dynamic mesh append helper
	addDyn := func(mesh modelMesh, transform func(vec3) vec3, tint color.NRGBA, legColor *color.NRGBA, group int, cull int8) {
		baseVert := uint32(len(out.dynVerts))
		idxStart := uint32(len(out.dynIndices))
		packed := packNRGBA(tint)
		for _, v := range mesh.vertices {
			wp := v.p
			if transform != nil {
				wp = transform(wp)
			}
			col := packed
			if legColor != nil {
				col = packNRGBA(blendColor(tint, *legColor, smooth(.38, .62, v.v)))
			}
			out.dynVerts = append(out.dynVerts, gpuVertex{
				X:      float32(wp.x),
				Y:      float32(wp.y),
				Z:      float32(wp.z),
				U:      float32(v.u),
				V:      float32(v.v),
				Color:  col,
				KeyIdx: -1,
			})
		}
		for _, ix := range mesh.indices {
			out.dynIndices = append(out.dynIndices, baseVert+uint32(ix[0]), baseVert+uint32(ix[1]), baseVert+uint32(ix[2]))
		}
		out.dynDraws = append(out.dynDraws, gpuDynDraw{
			indexStart: idxStart,
			indexCount: uint32(len(mesh.indices) * 3),
			cull:       cull,
		})
		// Sample vertices sparsely for dynamic group bounds.
		step := max(1, len(mesh.vertices)/24)
		for i := 0; i < len(mesh.vertices); i += step {
			wp := mesh.vertices[i].p
			if transform != nil {
				wp = transform(wp)
			}
			includePoint(group, wp)
		}
	}

	// Tail
	var points [6]vec3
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
	tailPts := points[:]
	tail := s.tube(func(t float64) vec3 { return catmull(tailPts, t) }, func(t float64) float64 { return .16 * .73 * (1 + .7*math.Pow(1-smooth(0, .16, t), 2)) }, v3(0, 0, 1))
	tailMat := mat34Mul(catMat, mat34RotateXYZ(0, 0, math.Sin(s.now/900)*.05*(1-s.tailDown)))
	addDyn(tail, tailMat.apply, hexColor(orColor(c.Tail, c.Fur)), nil, 2, 0)

	// Head
	headAt := s.headCenter()
	headMat := mat34Mul(
		mat34Translate(headAt),
		mat34Mul(
			mat34RotateXYZ(s.nod+s.thump*.05, s.turn, s.tilt),
			mat34Scale(v3(.86*.94, .86*1.01, .86)),
		),
	)
	headSphereMat := mat34Mul(headMat, mat34Scale(v3(.86, .66, .7)))
	out.draws = append(out.draws, gpuDrawItem{
		mesh:    gpuMeshSphere,
		cull:    1,
		texHalf: 1,
		mat:     headSphereMat.toFloat32(),
		color:   white,
	})
	includeSamples(0, unitSphereSamples, headSphereMat.apply)

	// Ears
	flick := 0.
	if s.act == "ear" {
		flick = math.Sin((s.actUntil-s.now)/420*math.Pi*2) * .28
	}
	earColor := colorFloat4(hexColor(orColor(c.Ear, c.Fur)))
	earInnerColor := colorFloat4(hexColor(c.Inner))
	for _, sign := range []float64{-1, 1} {
		angle := -sign * .24
		if sign < 0 {
			angle += flick
		} else {
			angle -= flick * .5
		}
		earMat := mat34Mul(
			headMat,
			mat34Mul(
				mat34Translate(v3(sign*.46*.95, .3, -.04)),
				mat34Mul(mat34RotateXYZ(0, 0, angle), mat34Scale(v3(1.05, 1.05, 1.05))),
			),
		)
		earMat32 := earMat.toFloat32()
		out.draws = append(out.draws,
			gpuDrawItem{mesh: gpuMeshEar, cull: 1, texHalf: -1, mat: earMat32, color: earColor},
			gpuDrawItem{mesh: gpuMeshEarInner, cull: 1, texHalf: -1, mat: earMat32, color: earInnerColor},
		)
		includeSamples(0, earMeshSamples, earMat.apply)
	}

	// Head patches (stripes, eyes, pupils, shut lids, yawn)
	addPatch := func(cx, cy, rx, ry, turn, lift float64, tint string) {
		cz := .7 * math.Sqrt(max(.03, 1-math.Pow(cx/.86, 2)-math.Pow(cy/.66, 2)))
		ax, az := 1., -(cx/(.86*.86))/(cz/(.7*.7))
		n := math.Hypot(ax, az)
		ax /= n
		az /= n
		by, bz := 1., -(cy/(.66*.66))/(cz/(.7*.7))
		n = math.Hypot(by, bz)
		by /= n
		bz /= n
		ct, st := math.Cos(turn), math.Sin(turn)
		mesh := s.parametric(20, 4, func(u, v float64) vec3 {
			a := u * 2 * math.Pi
			x, y := math.Cos(a)*rx*v, math.Sin(a)*ry*v
			lx, ly := x*ct-y*st, x*st+y*ct
			p := v3(cx+ax*lx, cy+by*ly, cz+az*lx+bz*ly)
			k := 1 / math.Sqrt(math.Pow(p.x/.86, 2)+math.Pow(p.y/.66, 2)+math.Pow(p.z/.7, 2))
			p = p.mul(k)
			normal := v3(p.x/(.86*.86), p.y/(.66*.66), p.z/(.7*.7)).unit()
			return p.add(normal.mul(lift))
		})
		addDyn(mesh, headMat.apply, hexColor(tint), nil, 0, -1)
	}
	for _, x := range []float64{-.2, 0, .2} {
		addPatch(x*.8, .5-math.Abs(x)*.25, .04, .09, 0, .006, c.Stripe)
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
		addPatch(sign*ex, eyc, r, h, -sign*.08, .008, tint)
		if s.lid < .45 {
			prx := er * .3
			dx := clamp(s.gazeX*er*.42, -(er*.9 - prx), er*.9-prx)
			room := h * math.Sqrt(max(0, 1-math.Pow((math.Abs(dx)+prx*.7)/er, 2)))
			pry := min(er*.62, room*.68)
			dy := clamp(-s.gazeY*iry*.34, -(room - pry), room-pry)
			addPatch(sign*ex+dx, eyc+dy, prx, pry, -sign*.04, .013, "#0b0b0b")
		}
		if shut {
			addPatch(sign*ex, eyc+h*.6, er*1.08, h, -sign*.08, .018, orColor(c.Lid, c.Fur))
		}
	}
	if yawn := s.yawn(); yawn > .04 {
		addPatch(0, -.29-.05*yawn, .03+.085*yawn, .01+.14*yawn, 0, .012, "#d8667c")
	}
	if s.act == "lick" || s.act == "groom" {
		k := math.Sin(s.now / 140)
		addBall(v3(.02, -.38-.05*k, .6), v3(.06, .085+.03*k, .04), "#f08a98", 0, false, &headMat)
	}

	// Whiskers (projected into output pixel coordinates for GPU analytic pass)
	innerW := hexColor(c.Whisker)
	outerW := hexColor(orColor(c.WhiskerOut, c.Line))
	for _, sign := range []float64{-1, 1} {
		for i := 0; i < 3; i++ {
			x, y := sign*.4, .31*.35-.2+.08-float64(i)*.085
			z := .7 * math.Sqrt(max(.03, 1-math.Pow(x/.86, 2)-math.Pow(y/.66, 2)))
			const steps = 16
			start := len(out.strokePts)
			worldRadius := 0.008 * 0.78 * 0.86
			whiskerRot := mat34RotateXYZ(0, -sign*.52, sign*(.2-float64(i)*.2))
			offset := v3(x, y, z+.008)
			for k := 0; k <= steps; k++ {
				t := float64(k) / steps
				local := quadratic(vec3{}, v3(sign*.24, .005, 0), v3(sign*.44, -.075, 0), t)
				wp := headMat.apply(whiskerRot.apply(local.mul(.78)).add(offset))
				p := s.camera.project(wp)
				r := &s.regions[0]
				rx, ry := float64(p.X)*invW, float64(p.Y)*invH
				r[0] = min(r[0], rx)
				r[1] = min(r[1], ry)
				r[2] = max(r[2], rx)
				r[3] = max(r[3], ry)
				out.strokePts = append(out.strokePts, nativeStrokePoint{
					X:      p.X,
					Y:      p.Y,
					Z:      p.Z,
					Radius: float32(worldRadius*s.camera.focal) * p.Z,
					T:      float32(t),
				})
			}
			out.strokes = append(out.strokes, nativeStroke{
				Points:     out.strokePts[start : start+steps+1],
				InnerColor: innerW,
				OuterColor: outerW,
				SplitT:     0.5,
			})
		}
	}

	// Front arms & paws
	var legPtr *color.NRGBA
	if c.Leg != "" {
		legCol := hexColor(c.Leg)
		legPtr = &legCol
	}
	furCol := hexColor(c.Fur)
	lineCol := hexColor(c.Line)
	for i, p := range s.paws {
		sign := float64(i*2 - 1)
		shoulder := upper(v3(sign*.25, 1.5*.98, .19))
		shoulder.y *= squat
		tip := p.pos.add(v3(0, .05*.89, -.1*.89))
		dx, dz, drop := tip.x-shoulder.x, tip.z-shoulder.z, shoulder.y-tip.y
		slack := clamp(1-drop/1.25, 0, 1)
		far := math.Hypot(dx, dz)
		control := v3(shoulder.x+dx*.5+sign*(.1*slack+.04*far), tip.y+drop*(.5-.35*slack)+.16*far, shoulder.z+dz*.5+.08+.45*slack+.1*far)
		outAmt, lifted := smooth(.6, 1, far), smooth(.25, .7, p.pos.y)
		control.z = mix(max(control.z, tip.z+.32), control.z, max(outAmt, lifted))
		rim := mix(.03, .013, max(outAmt, lifted))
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
			if shell == 0 {
				addDyn(limb, nil, lineCol, nil, 1, -1)
			} else {
				addDyn(limb, nil, furCol, legPtr, 1, 0)
			}
		}
		addBall(shoulder, v3(1, 1, 1).mul(.16*.97*1.6*1.02), c.Fur, 1, false, nil)
		addBall(p.pos.add(v3(0, -.012-.024*lifted, .022*(1-lifted))), v3(.216-.01*lifted, .118, .325-.01*lifted).mul(.89), c.Line, 1, true, nil)
		addBall(p.pos, v3(.2, .11, .31).mul(.89), c.Patch, 1, false, nil)
	}

	// Keyboard per-key dynamic offset + glow color (geometry stays static on GPU)
	eyeCol := hexColor(c.Eye)
	keyNormal := hexColor("#fbfbf3")
	keyAccent := hexColor("#f2b25c")
	keyMod := hexColor("#e3dfce")
	for _, k := range s.keys {
		offY := float32(0)
		if k.down {
			offY = -0.045
		}
		base := keyNormal
		if k.spec.Accent == "accent" || k.spec.Accent == "" && (k.spec.Code == "Enter" || k.spec.Code == "Backquote") {
			base = keyAccent
		} else if k.spec.Accent == "mod" || k.spec.Accent == "" && ((k.spec.Width > 1 && k.spec.Code != "Space") || len(k.spec.Code) >= 3 && (k.spec.Code[:3] == "Alt" || k.spec.Code[:3] == "Met" || k.spec.Code[:3] == "Con")) {
			base = keyMod
		}
		col := blendColor(base, eyeCol, k.glow)
		out.keys = append(out.keys, gpuKeyDraw{
			OffsetY: offY,
			R:       float32(col.R) / 255,
			G:       float32(col.G) / 255,
			B:       float32(col.B) / 255,
		})
	}
	center := (.2825 + (7.5-s.layout.Units/2)*.18) * s.dir()
	kbW, kbD := s.layout.Units*.18+.2, s.layout.Rows*.18+.2
	kbZ := .92 + s.layout.Rows/2*.18
	includeBox(3, v3(center-kbW/2, 0, kbZ-kbD/2), v3(center+kbW/2, .19, kbZ+kbD/2), nil)

	// Mouse
	mpos := s.mousePosition()
	wheelK := max(0, 1-(s.now-s.wheelAt)/260)
	wheel := 0.
	if wheelK > 0 {
		wheel = math.Sin((1 - wheelK) * math.Pi)
	}
	mouseMat := mat34Mul(mat34Translate(mpos), mat34RotateXYZ(-s.wheelDir*.07*wheel, 0, 0))
	addBall(v3(0, .1, 0), v3(.3*.77, .3*.47, .3*1.27), "#1c1d1a", 4, true, &mouseMat)
	mcolor := "#fbfbf3"
	if s.mouseDown {
		mcolor = c.Eye
	}
	addBall(v3(0, .1, 0), v3(.3*.7, .3*.42, .3*1.2), mcolor, 4, false, &mouseMat)
	addBall(v3(0, .215, .24), v3(.009, .01, .08), "#1c1d1a", 4, false, &mouseMat)
	addBall(v3(0, .222-.006*wheel, .16+s.wheelDir*.022*wheel), v3(.02, .015, .045), "#f2b25c", 4, false, &mouseMat)

	for i, r := range s.regions {
		x, y := clamp(r[0]-.012, 0, 1), clamp(r[1]-.012, 0, 1)
		s.regions[i] = [4]float64{x, y, clamp(r[2]+.012, 0, 1) - x, clamp(r[3]+.012, 0, 1) - y}
	}
}

// buildKeyboardGPUMesh packs the keyboard base and all keycap slabs into a
// single static vertex/index buffer rebuilt only when layout or mouse side changes.
func buildKeyboardGPUMesh(layout nativeLayout, leftMouse bool, keys []gpuKeySpec) ([]gpuVertex, []uint32) {
	var verts []gpuVertex
	var indices []uint32
	appendSlab := func(m modelMesh, offset vec3, tint color.NRGBA, keyIdx int32) {
		base := uint32(len(verts))
		col := packNRGBA(tint)
		for _, v := range m.vertices {
			p := v.p.add(offset)
			verts = append(verts, gpuVertex{
				X:      float32(p.x),
				Y:      float32(p.y),
				Z:      float32(p.z),
				Color:  col,
				KeyIdx: keyIdx,
			})
		}
		for _, ix := range m.indices {
			indices = append(indices, base+uint32(ix[0]), base+uint32(ix[1]), base+uint32(ix[2]))
		}
	}
	dir := 1.0
	if leftMouse {
		dir = -1.0
	}
	center := (.2825 + (7.5-layout.Units/2)*.18) * dir
	baseMesh := slab(layout.Units*.18+.2, layout.Rows*.18+.2, .11, .1)
	appendSlab(baseMesh, v3(center, 0, .92+layout.Rows/2*.18), hexColor("#22231f"), -1)
	slabs := make(map[[4]float64]modelMesh)
	for i, k := range keys {
		if i >= gpuMaxKeys {
			break
		}
		key := [4]float64{k.width*.18 - .03, k.height*.18 - .03, .035, .09}
		sm, ok := slabs[key]
		if !ok {
			sm = slab(key[0], key[1], key[2], key[3])
			slabs[key] = sm
		}
		at := k.at
		at.y -= .045
		appendSlab(sm, at, color.NRGBA{255, 255, 255, 255}, int32(i))
	}
	return verts, indices
}
