package mascot

import (
	"image"
	"math"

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
	triangles []nativeTriangle
	texture   *image.NRGBA
	picture   image.Image // a custom picture, drawn instead of triangles
	w, h      int         // model area in output pixels
	pad       int         // transparent margin for the outline, in output pixels
	samples   int         // samples per output pixel along each axis
	outline   float64     // outline radius in output pixels
	out       *image.RGBA // premultiplied output, (w+2pad)×(h+2pad)
}

// nativeRenderer owns the sample and coverage buffers. One goroutine uses it.
type nativeRenderer struct {
	samples *image.NRGBA
	depth   []float32
	stale   image.Rectangle // samples the previous frame drew
	scaled  *image.NRGBA
	alpha   []uint8 // model coverage per output pixel
	spans   []uint8 // horizontal maxima of alpha, one plane per half-width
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
	return image.Rect(x0+job.pad, y0+job.pad, x1+job.pad, y1+job.pad)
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
	// spans[k] holds, for each source row, the most coverage within k pixels
	// to either side. Rows outside box have none.
	for y := 0; y < bh; y++ {
		row := r.alpha[(box.Min.Y+y)*width : (box.Min.Y+y+1)*width]
		copy(spans[y*bw:(y+1)*bw], row[band.Min.X:band.Max.X])
		for k := 1; k <= reach; k++ {
			prev, next := spans[(k-1)*plane+y*bw:(k-1)*plane+(y+1)*bw], spans[k*plane+y*bw:k*plane+(y+1)*bw]
			for x := 0; x < bw; x++ {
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
	disc := func(widths []int, x, y int) uint8 {
		radius := len(widths) / 2
		value := uint8(0)
		for dy := -radius; dy <= radius; dy++ {
			row := y + dy - box.Min.Y
			if row < 0 || row >= bh {
				continue
			}
			if v := spans[widths[dy+radius]*plane+row*bw+x-band.Min.X]; v > value {
				value = v
			}
		}
		return value
	}
	for y := band.Min.Y; y < band.Max.Y; y++ {
		for x := band.Min.X; x < band.Max.X; x++ {
			i := (y*width + x) * 4
			a := uint32(job.out.Pix[i+3])
			if a == 255 {
				continue // inside the model, which hides the outline
			}
			coverage := float64(disc(halves[0], x, y))
			if fraction > 0 {
				coverage += (float64(disc(halves[1], x, y)) - coverage) * fraction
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

// nativeWorker renders jobs off the UI thread, one at a time. The UI thread
// only builds triangles and swaps finished bitmaps, so window moves, input
// and the settings page do not wait for pixels.
type nativeWorker struct {
	jobs, done chan *nativeJob
}

func startNativeWorker() *nativeWorker {
	w := &nativeWorker{jobs: make(chan *nativeJob), done: make(chan *nativeJob, 1)}
	go func() {
		var renderer nativeRenderer
		for job := range w.jobs {
			renderer.render(job)
			w.done <- job
		}
	}()
	return w
}

func (w *nativeWorker) stop() { close(w.jobs) }
