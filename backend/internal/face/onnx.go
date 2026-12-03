//go:build cgo

package face

import (
	"fmt"
	"log/slog"
	"sync"

	ort "github.com/yalue/onnxruntime_go"
)

// The ONNX Runtime environment (dlopen'ed library + OrtEnv) is process-global. It is created on the first session
// and then kept: destroying and re-creating it (DestroyEnvironment → dlclose) leaked ~20 MB per cycle in tests, while
// keeping it stays flat at ~35-45 MB RSS above baseline after first use (about half of it file-backed library pages).
// The session holding the model is released when idle; before the first Analyze nothing is loaded at all.
var (
	envOnce sync.Once
	envErr  error
)

func acquireEnv(libPath string) error {
	envOnce.Do(func() {
		ort.SetSharedLibraryPath(libPath)
		if envErr = ort.InitializeEnvironment(ort.WithLogLevelError()); envErr == nil {
			slog.Debug("onnxruntime initialised", "lib", libPath, "version", ort.GetVersion())
		}
	})
	return envErr
}

// Load returns an analyzer for dir (models + LibFile) or a wrapped ErrUnavailable. It only checks the files;
// ONNX Runtime is initialised on the first call (an init failure there is also wrapped in ErrUnavailable).
// The analyzer is safe for concurrent use; the concrete type has Close().
func Load(dir string) (Analyzer, error) {
	f, id, err := checkFiles(dir)
	if err != nil {
		return nil, err
	}
	return newLazy(id, func() (session, error) { return newOrtSession(f) }, DefaultIdleTimeout), nil
}

var detStrides = []int{8, 16, 32}

type ortSession struct {
	age, gender, det     *ort.AdvancedSession
	input, agesOut, gOut *ort.Tensor[float32]
	detIn                *ort.Tensor[float32]
	detOut               []*ort.Tensor[float32] // cls_8,16,32, obj_8,16,32, bbox_8,16,32, kps_8,16,32
}

func newOrtSession(f files) (session, error) {
	if err := acquireEnv(f.lib); err != nil {
		return nil, fmt.Errorf("%w: onnxruntime: %v", ErrUnavailable, err)
	}
	o := &ortSession{}
	fail := func(what string, err error) (session, error) {
		o.destroy()
		if what == "session" {
			return nil, fmt.Errorf("%w: session: %v", ErrUnavailable, err)
		}
		return nil, fmt.Errorf("face: %s: %w", what, err)
	}
	var err error
	if o.input, err = ort.NewEmptyTensor[float32](ort.NewShape(1, 3, Size, Size)); err != nil {
		return fail("tensors", err)
	}
	if o.agesOut, err = ort.NewEmptyTensor[float32](ort.NewShape(1, int64(len(AgeBrackets)))); err != nil {
		return fail("tensors", err)
	}
	if o.gOut, err = ort.NewEmptyTensor[float32](ort.NewShape(1, 2)); err != nil {
		return fail("tensors", err)
	}
	if o.detIn, err = ort.NewEmptyTensor[float32](ort.NewShape(1, 3, DetSize, DetSize)); err != nil {
		return fail("tensors", err)
	}
	var detNames []string
	for _, kind := range []struct {
		name  string
		width int64
	}{{"cls", 1}, {"obj", 1}, {"bbox", 4}, {"kps", 10}} {
		for _, s := range detStrides {
			n := int64(DetSize / s * (DetSize / s))
			t, err := ort.NewEmptyTensor[float32](ort.NewShape(1, n, kind.width))
			if err != nil {
				return fail("tensors", err)
			}
			o.detOut = append(o.detOut, t)
			detNames = append(detNames, fmt.Sprintf("%s_%d", kind.name, s))
		}
	}
	opts, err := ort.NewSessionOptions()
	if err != nil {
		return fail("session options", err)
	}
	defer opts.Destroy()
	// background work: two threads keep a ViT inference around 0.2 s and leave the CPU to the API
	_ = opts.SetIntraOpNumThreads(2)
	_ = opts.SetInterOpNumThreads(1)
	_ = opts.SetCpuMemArena(false) // no arena: memory is returned when the session is destroyed
	// no pre-packed weight copies (MatMul pre-packing duplicates the ViT weights in memory): ~half the RSS, inference
	// time about the same for single images
	_ = opts.AddSessionConfigEntry("session.disable_prepacking", "1")
	if o.age, err = ort.NewAdvancedSession(f.age, []string{"pixel_values"}, []string{"probs"},
		[]ort.Value{o.input}, []ort.Value{o.agesOut}, opts); err != nil {
		return fail("session", err)
	}
	if o.gender, err = ort.NewAdvancedSession(f.gender, []string{"pixel_values"}, []string{"probs"},
		[]ort.Value{o.input}, []ort.Value{o.gOut}, opts); err != nil {
		return fail("session", err)
	}
	outs := make([]ort.Value, len(o.detOut))
	for i, t := range o.detOut {
		outs[i] = t
	}
	if o.det, err = ort.NewAdvancedSession(f.detector, []string{"input"}, detNames, []ort.Value{o.detIn}, outs, opts); err != nil {
		return fail("session", err)
	}
	return o, nil
}

func (o *ortSession) classify(x []float32) ([]float32, float32, float32, error) {
	copy(o.input.GetData(), x)
	if err := o.age.Run(); err != nil {
		return nil, 0, 0, err
	}
	if err := o.gender.Run(); err != nil {
		return nil, 0, 0, err
	}
	g := o.gOut.GetData()
	return append([]float32(nil), o.agesOut.GetData()...), g[0], g[1], nil
}

func (o *ortSession) detect(x []float32) ([]detOutput, error) {
	copy(o.detIn.GetData(), x)
	if err := o.det.Run(); err != nil {
		return nil, err
	}
	n := len(detStrides)
	out := make([]detOutput, n)
	for i, s := range detStrides {
		out[i] = detOutput{stride: s,
			cls: append([]float32(nil), o.detOut[i].GetData()...), obj: append([]float32(nil), o.detOut[n+i].GetData()...),
			bbox: append([]float32(nil), o.detOut[2*n+i].GetData()...), kps: append([]float32(nil), o.detOut[3*n+i].GetData()...)}
	}
	return out, nil
}

func (o *ortSession) destroy() {
	for _, s := range []*ort.AdvancedSession{o.age, o.gender, o.det} {
		if s != nil {
			s.Destroy()
		}
	}
	for _, t := range append([]*ort.Tensor[float32]{o.input, o.agesOut, o.gOut, o.detIn}, o.detOut...) {
		if t != nil {
			t.Destroy()
		}
	}
}
