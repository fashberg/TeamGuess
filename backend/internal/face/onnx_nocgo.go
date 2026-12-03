//go:build !cgo

package face

import "fmt"

// Load: the ONNX Runtime binding needs cgo; builds with CGO_ENABLED=0 never have the model.
func Load(dir string) (Analyzer, error) {
	return nil, fmt.Errorf("%w: built without cgo", ErrUnavailable)
}
