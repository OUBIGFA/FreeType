//go:build !windows

package mascot

type d3d11Renderer struct{}

func newD3D11Renderer() (*d3d11Renderer, error)  { return nil, nil }
func (r *d3d11Renderer) render(*nativeJob) error { return nil }
func (r *d3d11Renderer) release()                {}
