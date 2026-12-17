package mascot

import (
	"image"
	"math"
	"runtime"
	"sync/atomic"

	"golang.org/x/image/draw"
)

// The upstream WebGL renderer draws with 4× multisampling at up to 1.5
// device pixels per DIP. The native renderer matches that: each output pixel
// averages 2×2 samples, so silhouettes are smooth and breathing, which moves
// edges by fractions of a pixel, changes coverage instead of jumping by whole
// pixels.
const (
	nativeSamples    = 2
	maxNativeDensity = 1.5
)

// The outline's colour, premultiplied by its coverage when composited.
var outlineColor = [3]uint32{241, 238, 226}

// nativeJob is one frame for the render worker. The UI thread fills it and
// does not touch triangles, texture or out until the worker returns it.
type nativeJob struct {
	triangles      []nativeTriangle
	strokes        []nativeStroke
	texture        *image.NRGBA
	picture        image.Image // a custom picture, drawn instead of triangles
	useGPU         bool
	fallbackNeeded bool
	gpu            nativeGPUFrame
	w, h           int         // model area in output pixels
	pad            int         // transparent margin for the outline, in output pixels
	samples        int         // samples per output pixel along each axis
	outline        float64     // outline radius in output pixels
	out            *image.RGBA // premultiplied output, (w+2pad)×(h+2pad)
}

// nativeRenderer owns the sample and coverage buffers. One goroutine uses it.
type nativeRenderer struct {
	samples *image.NRGBA
	depth   []float32
	stale   image.Rectangle // samples the previous frame drew
	scaled  *image.NRGBA
	alpha   []uint8 // model coverage per output pixel
	spans   []uint8 // horizontal maxima of alpha, one plane per half-width
	covered []int   // first and last covered column of each outline source row
}

func (r *nativeRenderer) render(job *nativeJob) {
	width, height := job.w+2*job.pad, job.h+2*job.pad
	if job.out == nil || job.out.Rect.Dx() != width || job.out.Rect.Dy() != height {
		job.out = image.NewRGBA(image.Rect(0, 0, width, height))
	} else {
		clear(job.out.Pix)
	}
	if len(r.alpha) != width*height {
		r.alpha = make([]uint8, width*height)
	} else {
		clear(r.alpha)
	}
	var box image.Rectangle
	if job.picture != nil {
		box = r.drawPicture(job)
	} else {
		box = r.resolve(job)
	}
	if job.outline > 0 && !box.Empty() {
		r.outline(job, box)
	}
}

// resolve rasterizes the triangles at samples² samples per pixel and
// averages them into premultiplied output pixels and coverage.
func (r *nativeRenderer) resolve(job *nativeJob) image.Rectangle {
	n := job.samples
	sw, sh := job.w*n, job.h*n
	if r.samples == nil || r.samples.Rect.Dx() != sw || r.samples.Rect.Dy() != sh {
		r.samples = image.NewNRGBA(image.Rect(0, 0, sw, sh))
		r.depth = make([]float32, sw*sh)
		r.stale = image.Rectangle{}
	}
	drawn := rasterInto(r.samples, r.depth, job.triangles, job.texture, r.stale)
	r.stale = drawn
	if drawn.Empty() {
		return image.Rectangle{}
	}
	x0, y0 := drawn.Min.X/n, drawn.Min.Y/n
	x1, y1 := (drawn.Max.X+n-1)/n, (drawn.Max.Y+n-1)/n
	width, count := job.w+2*job.pad, uint32(n*n)
	pix, stride := r.samples.Pix, r.samples.Stride
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			var red, green, blue, alpha uint32
			for sy := y * n; sy < y*n+n; sy++ {
				for j := sy*stride + x*n*4; j < sy*stride+(x*n+n)*4; j += 4 {
					if a := uint32(pix[j+3]); a != 0 {
						red += uint32(pix[j]) * a
						green += uint32(pix[j+1]) * a
						blue += uint32(pix[j+2]) * a
						alpha += a
					}
				}
			}
			if alpha == 0 {
				continue
			}
			o := (y+job.pad)*width + x + job.pad
			i := o * 4
			job.out.Pix[i] = uint8((red + 255*count/2) / (255 * count))
			job.out.Pix[i+1] = uint8((green + 255*count/2) / (255 * count))
			job.out.Pix[i+2] = uint8((blue + 255*count/2) / (255 * count))
			a := uint8((alpha + count/2) / count)
			job.out.Pix[i+3], r.alpha[o] = a, a
		}
	}
	box := image.Rect(x0+job.pad, y0+job.pad, x1+job.pad, y1+job.pad)
	if len(job.strokes) > 0 {
		box = r.drawStrokes(job, box)
	}
	return box
}

// drawStrokes composites analytically anti-aliased 3D polylines (whiskers)
// onto job.out using the 2×2 sample depth buffer for occlusion.
func (r *nativeRenderer) drawStrokes(job *nativeJob, box image.Rectangle) image.Rectangle {
	n := job.samples
	invN := float32(1) / float32(n)
	sw := job.w * n
	width := job.w + 2*job.pad
	minX, minY, maxX, maxY := job.w, job.h, -1, -1
	for _, stroke := range job.strokes {
		pts := stroke.Points
		if len(pts) < 2 {
			continue
		}
		bx0, by0 := float32(job.w), float32(job.h)
		bx1, by1 := float32(-1), float32(-1)
		maxRad := float32(0)
		for _, pt := range pts {
			x, y, rad := pt.X*invN, pt.Y*invN, pt.Radius*invN
			if x < bx0 {
				bx0 = x
			}
			if y < by0 {
				by0 = y
			}
			if x > bx1 {
				bx1 = x
			}
			if y > by1 {
				by1 = y
			}
			if rad > maxRad {
				maxRad = rad
			}
		}
		margin := maxRad + 1.0
		ix0 := max(0, int(math.Floor(float64(bx0-margin))))
		iy0 := max(0, int(math.Floor(float64(by0-margin))))
		ix1 := min(job.w-1, int(math.Ceil(float64(bx1+margin))))
		iy1 := min(job.h-1, int(math.Ceil(float64(by1+margin))))
		for y := iy0; y <= iy1; y++ {
			py := float32(y) + 0.5
			for x := ix0; x <= ix1; x++ {
				px := float32(x) + 0.5
				bestD2 := float32(1e30)
				var bestZ, bestR, bestT float32
				for k := 0; k < len(pts)-1; k++ {
					a, b := pts[k], pts[k+1]
					ax, ay := a.X*invN, a.Y*invN
					dx, dy := b.X*invN-ax, b.Y*invN-ay
					len2 := dx*dx + dy*dy
					var u float32
					if len2 > 1e-12 {
						u = ((px-ax)*dx + (py-ay)*dy) / len2
						if u < 0 {
							u = 0
						} else if u > 1 {
							u = 1
						}
					}
					cx, cy := ax+u*dx, ay+u*dy
					ddx, ddy := px-cx, py-cy
					d2 := ddx*ddx + ddy*ddy
					if d2 < bestD2 {
						bestD2 = d2
						bestZ = a.Z + u*(b.Z-a.Z)
						bestR = (a.Radius + u*(b.Radius-a.Radius)) * invN
						bestT = a.T + u*(b.T-a.T)
					}
				}
				d := float32(math.Sqrt(float64(bestD2)))
				lo := max(-bestR, d-0.5)
				hi := min(bestR, d+0.5)
				cov := hi - lo
				if cov <= 0 {
					continue
				}
				visible := 0
				for sy := y * n; sy < y*n+n; sy++ {
					row := sy * sw
					for sx := x * n; sx < x*n+n; sx++ {
						if bestZ > r.depth[row+sx] {
							visible++
						}
					}
				}
				if visible == 0 {
					continue
				}
				srcA := cov * float32(visible) / float32(n*n)
				if srcA > 1 {
					srcA = 1
				}
				blend := float32(0)
				if bestT > stroke.SplitT-0.05 {
					if bestT >= stroke.SplitT+0.05 {
						blend = 1
					} else {
						blend = (bestT - (stroke.SplitT - 0.05)) / 0.1
					}
				}
				sr := float32(stroke.InnerColor.R)*(1-blend) + float32(stroke.OuterColor.R)*blend
				sg := float32(stroke.InnerColor.G)*(1-blend) + float32(stroke.OuterColor.G)*blend
				sb := float32(stroke.InnerColor.B)*(1-blend) + float32(stroke.OuterColor.B)*blend
				o := (y+job.pad)*width + x + job.pad
				i := o * 4
				invA := 1 - srcA
				job.out.Pix[i] = uint8(min(255.0, float64(sr*srcA+float32(job.out.Pix[i])*invA+0.5)))
				job.out.Pix[i+1] = uint8(min(255.0, float64(sg*srcA+float32(job.out.Pix[i+1])*invA+0.5)))
				job.out.Pix[i+2] = uint8(min(255.0, float64(sb*srcA+float32(job.out.Pix[i+2])*invA+0.5)))
				outA := uint8(min(255.0, float64(255*srcA+float32(job.out.Pix[i+3])*invA+0.5)))
				job.out.Pix[i+3], r.alpha[o] = outA, outA
				minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
			}
		}
	}
	if maxX >= minX {
		strokeBox := image.Rect(minX+job.pad, minY+job.pad, maxX+1+job.pad, maxY+1+job.pad)
		if box.Empty() {
			return strokeBox
		}
		return box.Union(strokeBox)
	}
	return box
}

// drawPicture scales a custom picture into the model area, keeping its
// aspect ratio, as the triangles' camera keeps the model's.
func (r *nativeRenderer) drawPicture(job *nativeJob) image.Rectangle {
	if r.scaled == nil || r.scaled.Rect.Dx() != job.w || r.scaled.Rect.Dy() != job.h {
		r.scaled = image.NewNRGBA(image.Rect(0, 0, job.w, job.h))
	} else {
		clear(r.scaled.Pix)
	}
	source := job.picture.Bounds()
	scale := min(float64(job.w)/float64(source.Dx()), float64(job.h)/float64(source.Dy()))
	iw, ih := int(float64(source.Dx())*scale), int(float64(source.Dy())*scale)
	target := image.Rect((job.w-iw)/2, (job.h-ih)/2, (job.w+iw)/2, (job.h+ih)/2)
	draw.BiLinear.Scale(r.scaled, target, job.picture, source, draw.Src, nil)
	width := job.w + 2*job.pad
	for y := target.Min.Y; y < target.Max.Y; y++ {
		for x := target.Min.X; x < target.Max.X; x++ {
			j := y*r.scaled.Stride + x*4
			a := uint32(r.scaled.Pix[j+3])
			if a == 0 {
				continue
			}
			o := (y+job.pad)*width + x + job.pad
			i := o * 4
			job.out.Pix[i] = uint8(uint32(r.scaled.Pix[j]) * a / 255)
			job.out.Pix[i+1] = uint8(uint32(r.scaled.Pix[j+1]) * a / 255)
			job.out.Pix[i+2] = uint8(uint32(r.scaled.Pix[j+2]) * a / 255)
			job.out.Pix[i+3], r.alpha[o] = uint8(a), uint8(a)
		}
	}
	return target.Add(image.Pt(job.pad, job.pad))
}

// outline composites a light border under the model. Its coverage is the
// model's coverage dilated by a disc, so it keeps the model's anti-aliased
// edge and rounds at corners; a square kernel cut ears and paws diagonally.
// A fractional radius blends the discs of the two nearest whole radii.
func (r *nativeRenderer) outline(job *nativeJob, box image.Rectangle) {
	inner := int(job.outline)
	fraction := job.outline - float64(inner)
	reach := inner
	if fraction > 0 {
		reach++
	}
	width, height := job.w+2*job.pad, job.h+2*job.pad
	band := box.Inset(-reach).Intersect(image.Rect(0, 0, width, height))
	bw, bh := band.Dx(), box.Dy()
	plane := bw * bh
	if cap(r.spans) < plane*(reach+1) {
		r.spans = make([]uint8, plane*(reach+1))
	}
	spans := r.spans[:plane*(reach+1)]
	if cap(r.covered) < 2*bh {
		r.covered = make([]int, 2*bh)
	}
	// covered holds, for each source row, the first and last band column
	// with coverage (first > last when none). The model is much narrower
	// than its bounding box above the keyboard: columns farther than reach
	// from any covered pixel of the rows in reach get no outline, so the
	// passes below skip them.
	covered := r.covered[:2*bh]
	// spans[k] holds, for each source row, the most coverage within k pixels
	// to either side. Rows outside box have none.
	for y := 0; y < bh; y++ {
		row := r.alpha[(box.Min.Y+y)*width : (box.Min.Y+y+1)*width]
		source := row[band.Min.X:band.Max.X]
		copy(spans[y*bw:(y+1)*bw], source)
		first, last := bw, -1
		for x, a := range source {
			if a != 0 {
				first = min(first, x)
				last = x
			}
		}
		covered[2*y], covered[2*y+1] = first, last
		for k := 1; k <= reach; k++ {
			prev, next := spans[(k-1)*plane+y*bw:(k-1)*plane+(y+1)*bw], spans[k*plane+y*bw:k*plane+(y+1)*bw]
			clear(next)
			for x := max(0, first-k); x <= min(bw-1, last+k); x++ {
				value := prev[x]
				if left := band.Min.X + x - k; left >= 0 && row[left] > value {
					value = row[left]
				}
				if right := band.Min.X + x + k; right < width && row[right] > value {
					value = row[right]
				}
				next[x] = value
			}
		}
	}
	// A disc of radius n holds the offsets with dx²+dy² <= n²+n: its axis
	// reach is exactly n pixels, as the former border's was.
	var halves [2][]int
	for i := range halves {
		radius := inner + i
		for dy := -radius; dy <= radius; dy++ {
			halves[i] = append(halves[i], int(math.Sqrt(float64(radius*radius+radius-dy*dy))))
		}
	}
	// rows[i] lists, for the output row being drawn, where each source row
	// of disc i starts in spans: the plane of its half-width at that dy.
	var rows [2][]int
	for y := band.Min.Y; y < band.Max.Y; y++ {
		from, to := bw, -1
		for i, widths := range halves {
			radius := len(widths) / 2
			rows[i] = rows[i][:0]
			for dy := -radius; dy <= radius; dy++ {
				row := y + dy - box.Min.Y
				if row < 0 || row >= bh {
					continue
				}
				rows[i] = append(rows[i], widths[dy+radius]*plane+row*bw)
				from, to = min(from, covered[2*row]-reach), max(to, covered[2*row+1]+reach)
			}
		}
		for x := max(0, from); x <= min(bw-1, to); x++ {
			i := (y*width + band.Min.X + x) * 4
			a := uint32(job.out.Pix[i+3])
			if a == 255 {
				continue // inside the model, which hides the outline
			}
			near := uint8(0)
			for _, start := range rows[0] {
				near = max(near, spans[start+x])
			}
			coverage := float64(near)
			if fraction > 0 {
				far := uint8(0)
				for _, start := range rows[1] {
					far = max(far, spans[start+x])
				}
				coverage += (float64(far) - coverage) * fraction
			}
			o := uint32(coverage + .5)
			if o == 0 {
				continue
			}
			o = o * (255 - a) / 255
			job.out.Pix[i] += uint8(outlineColor[0] * o / 255)
			job.out.Pix[i+1] += uint8(outlineColor[1] * o / 255)
			job.out.Pix[i+2] += uint8(outlineColor[2] * o / 255)
			job.out.Pix[i+3] += uint8(o)
		}
	}
}

// nativeWorker renders jobs off the UI thread, one at a time. On Windows it
// prefers a hardware Direct3D 11 4× MSAA renderer on its own OS thread, and
// falls back automatically to the CPU software renderer when hardware D3D11 is
// unavailable.
type nativeWorker struct {
	jobs, done chan *nativeJob
	exited     chan struct{}
	gpu        atomic.Bool
}

func startNativeWorker() *nativeWorker {
	w := &nativeWorker{
		jobs:   make(chan *nativeJob),
		done:   make(chan *nativeJob, 1),
		exited: make(chan struct{}),
	}
	ready := make(chan bool, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(w.exited)

		d3d, err := newD3D11Renderer()
		if err != nil {
			d3d = nil
		}
		if d3d != nil {
			defer func() {
				if d3d != nil {
					d3d.release()
				}
			}()
		}
		w.gpu.Store(d3d != nil)
		ready <- (d3d != nil)

		var renderer nativeRenderer
		for job := range w.jobs {
			job.fallbackNeeded = false
			if job.useGPU && job.picture == nil {
				if d3d != nil {
					if err := d3d.render(job); err != nil {
						d3d.release()
						d3d = nil
						w.gpu.Store(false)
						job.fallbackNeeded = true
					}
				} else {
					job.fallbackNeeded = true
				}
			} else {
				renderer.render(job)
			}
			w.done <- job
		}
	}()
	<-ready
	return w
}

func (w *nativeWorker) usesGPU() bool {
	return w != nil && w.gpu.Load()
}

func (w *nativeWorker) stop() {
	close(w.jobs)
	<-w.exited
}
