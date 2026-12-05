package mascot

import "math"

// The scene uses the same axes and perspective as 7paws: Y up, Z toward
// the viewer. These small geometry helpers are private to this fixed model.
type vec3 struct{ x, y, z float64 }

func v3(x, y, z float64) vec3     { return vec3{x, y, z} }
func (a vec3) add(b vec3) vec3    { return v3(a.x+b.x, a.y+b.y, a.z+b.z) }
func (a vec3) sub(b vec3) vec3    { return v3(a.x-b.x, a.y-b.y, a.z-b.z) }
func (a vec3) mul(k float64) vec3 { return v3(a.x*k, a.y*k, a.z*k) }
func (a vec3) dot(b vec3) float64 { return a.x*b.x + a.y*b.y + a.z*b.z }
func (a vec3) cross(b vec3) vec3  { return v3(a.y*b.z-a.z*b.y, a.z*b.x-a.x*b.z, a.x*b.y-a.y*b.x) }
func (a vec3) length() float64    { return math.Sqrt(a.dot(a)) }
func (a vec3) unit() vec3 {
	if n := a.length(); n > 1e-12 {
		return a.mul(1 / n)
	}
	return vec3{}
}
func (a vec3) lerp(b vec3, k float64) vec3 { return a.add(b.sub(a).mul(k)) }
func mix(a, b, t float64) float64          { return a + (b-a)*t }
func clamp(x, a, b float64) float64        { return max(a, min(b, x)) }
func smooth(a, b, x float64) float64       { t := clamp((x-a)/(b-a), 0, 1); return t * t * (3 - 2*t) }
func (a vec3) rotate(x, y, z float64) vec3 {
	// Three.js Euler XYZ: matrix Rz is applied first, then Ry, then Rx.
	cz, sz := math.Cos(z), math.Sin(z)
	a = v3(a.x*cz-a.y*sz, a.x*sz+a.y*cz, a.z)
	cy, sy := math.Cos(y), math.Sin(y)
	a = v3(a.x*cy+a.z*sy, a.y, -a.x*sy+a.z*cy)
	cx, sx := math.Cos(x), math.Sin(x)
	return v3(a.x, a.y*cx-a.z*sx, a.y*sx+a.z*cx)
}

func rotation(x, y, z float64) func(vec3) vec3 {
	cx, sx, cy, sy, cz, sz := math.Cos(x), math.Sin(x), math.Cos(y), math.Sin(y), math.Cos(z), math.Sin(z)
	return func(a vec3) vec3 {
		a = v3(a.x*cz-a.y*sz, a.x*sz+a.y*cz, a.z)
		a = v3(a.x*cy+a.z*sy, a.y, -a.x*sy+a.z*cy)
		return v3(a.x, a.y*cx-a.z*sx, a.y*sx+a.z*cx)
	}
}

type modelVertex struct {
	p    vec3
	u, v float64
}
type modelMesh struct {
	vertices []modelVertex
	indices  [][3]int
}

func parametric(cols, rows int, fn func(u, v float64) vec3) modelMesh {
	m := modelMesh{vertices: make([]modelVertex, 0, (cols+1)*(rows+1)), indices: make([][3]int, 0, cols*rows*2)}
	for j := 0; j <= rows; j++ {
		for i := 0; i <= cols; i++ {
			u, v := float64(i)/float64(cols), float64(j)/float64(rows)
			m.vertices = append(m.vertices, modelVertex{fn(u, v), u, v})
		}
	}
	for j := 0; j < rows; j++ {
		for i := 0; i < cols; i++ {
			a := j*(cols+1) + i
			b := a + 1
			c := a + cols + 1
			d := c + 1
			m.indices = append(m.indices, [3]int{a, b, c}, [3]int{b, d, c})
		}
	}
	return m
}

func (s *NativeScene) parametric(cols, rows int, fn func(u, v float64) vec3) modelMesh {
	key := [2]int{cols, rows}
	mesh := s.meshes[key]
	if mesh == nil {
		m := parametric(cols, rows, fn)
		s.meshes[key] = &m
		return m
	}
	for i := range mesh.vertices {
		v := &mesh.vertices[i]
		v.p = fn(v.u, v.v)
	}
	return *mesh
}

var unitSphere = parametric(24, 16, func(u, v float64) vec3 {
	// SphereGeometry's UV orientation matches the authored head markings.
	a, t := u*2*math.Pi, (1-v)*math.Pi
	return v3(-math.Cos(a)*math.Sin(t), math.Cos(t), math.Sin(a)*math.Sin(t))
})

func quadratic(a, b, c vec3, t float64) vec3 {
	return a.mul((1 - t) * (1 - t)).add(b.mul(2 * (1 - t) * t)).add(c.mul(t * t))
}
func catmull(points []vec3, t float64) vec3 {
	p := t * float64(len(points)-1)
	i := min(len(points)-2, int(p))
	f := p - float64(i)
	a, b := points[i], points[i+1]
	p0, p3 := a.mul(2).sub(b), b.mul(2).sub(a)
	if i > 0 {
		p0 = points[i-1]
	}
	if i+2 < len(points) {
		p3 = points[i+2]
	}
	v0, v1 := b.sub(p0).mul(.5), p3.sub(a).mul(.5)
	return a.mul(2*f*f*f - 3*f*f + 1).add(b.mul(-2*f*f*f + 3*f*f)).add(v0.mul(f*f*f - 2*f*f + f)).add(v1.mul(f*f*f - f*f))
}

func tube(path func(float64) vec3, radius func(float64) float64, ref vec3) modelMesh {
	return tubeWith(parametric, path, radius, ref)
}
func (s *NativeScene) tube(path func(float64) vec3, radius func(float64) float64, ref vec3) modelMesh {
	return tubeWith(s.parametric, path, radius, ref)
}
func tubeWith(makeMesh func(int, int, func(float64, float64) vec3) modelMesh, path func(float64) vec3, radius func(float64) float64, ref vec3) modelMesh {
	const segments, sides, caps = 24, 10, 4
	// Every vertex of a ring shares its path and frame. Evaluate those once,
	// then reuse them around the ring instead of repeating spline work ten times.
	var centers, normals, binormals [segments + caps + 1]vec3
	var radii [segments + caps + 1]float64
	for r := 0; r <= segments+caps; r++ {
		t := min(1, float64(r)/segments)
		p := path(t)
		tangent := path(min(1, t+.0001)).sub(path(max(0, t-.0001))).unit()
		rad := radius(t)
		if r > segments {
			a := float64(r-segments) / caps * math.Pi / 2
			p = p.add(tangent.mul(rad * math.Sin(a)))
			rad *= math.Cos(a)
		}
		n := ref.sub(tangent.mul(ref.dot(tangent))).unit()
		centers[r], normals[r], binormals[r], radii[r] = p, n, tangent.cross(n), rad
	}
	var cs, ss [sides + 1]float64
	for i := range cs {
		cs[i], ss[i] = math.Cos(float64(i)/sides*2*math.Pi), math.Sin(float64(i)/sides*2*math.Pi)
	}
	return makeMesh(sides, segments+caps, func(u, v float64) vec3 {
		r, i := int(math.Round(v*(segments+caps))), int(math.Round(u*sides))
		return centers[r].add(normals[r].mul(cs[i] * radii[r])).add(binormals[r].mul(ss[i] * radii[r]))
	})
}

// The original SplineCurve samples a Catmull-Rom curve before looking up Y.
// Cache the table when constructing the fixed model, rather than each frame.
func profile(points [][2]float64) func(float64) float64 {
	v := make([]vec3, len(points))
	for i, p := range points {
		v[i] = v3(p[0], p[1], 0)
	}
	table := make([]vec3, 121)
	for i := range table {
		table[i] = catmull(v, float64(i)/120)
	}
	return func(x float64) float64 {
		i := 0
		for i < len(table)-2 && table[i+1].x < x {
			i++
		}
		a, b := table[i], table[i+1]
		return mix(a.y, b.y, clamp((x-a.x)/max(1e-6, b.x-a.x), 0, 1))
	}
}
