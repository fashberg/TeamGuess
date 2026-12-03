// Package face analyses profile photos locally on the CPU: a coarse age bracket + gender estimate (Gesichts-Match)
// and the position of the face (auto crop).
//
// Models (vendored in third_party/agegender, see its README):
//   - age + gender: two ViT-base classifiers fine-tuned on FairFace (dima806/fairface_age_image_detection and
//     dima806/fairface_gender_image_detection), exported to ONNX and int8-quantised (dynamic). Input: the displayed
//     square photo, 224×224 RGB normalised to −1..1; outputs: softmax over 9 age groups / (female, male).
//   - face detection: OpenCV Zoo YuNet 2023mar (Apache-2.0), 640×640 BGR, boxes + 5 landmarks.
//
// All run via ONNX Runtime (MIT). Everything is processed in memory: nothing (crops, tensors, embeddings) is stored.
// The model directory (env FACE_MODEL_DIR, default backend/third_party/agegender, image /opt/face) contains the files
// below. Load only checks them; the ONNX Runtime environment and sessions are created on the first call and released
// again after an idle timeout, so an idle API keeps no model in memory.
package face

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	stddraw "image/draw"
	_ "image/jpeg" // decoders
	_ "image/png"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// ErrUnavailable: a model file or the ONNX Runtime library is missing / not loadable (the feature is then simply off).
var ErrUnavailable = errors.New("face model unavailable")

const (
	AgeModelFile    = "fairface-age-vit.int8.onnx"
	GenderModelFile = "fairface-gender-vit.int8.onnx"
	DetectorFile    = "face_detection_yunet_2023mar.onnx"
	LibFile         = "libonnxruntime.so" // ONNX Runtime shared library (C API version must match the Go binding)
	Size            = 224                 // classifier input width/height
	DetSize         = 640                 // detector input width/height
	modelBase       = "fairface-vit"
	// DefaultIdleTimeout: the sessions are released after this long without calls.
	DefaultIdleTimeout = 5 * time.Minute
)

// AgeBrackets: the classifier's age groups (output order).
var AgeBrackets = []string{"0-2", "3-9", "10-19", "20-29", "30-39", "40-49", "50-59", "60-69", "70+"}

type Result struct {
	AgeBracket string  // one of AgeBrackets
	Gender     string  // "m" | "f"
	GenderConf float64 // softmax probability of the chosen gender (0.5..1)
}

// Face: a detected face in pixels of the original image (box top-left + size, landmarks: right eye, left eye,
// nose tip, right and left mouth corner), Score 0..1.
type Face struct {
	X, Y, W, H float64
	Landmarks  [5][2]float64
	Score      float64
}

type Analyzer interface {
	// Analyze: img = JPEG/PNG/WebP bytes of the profile photo (its centred square is analysed, as displayed).
	Analyze(ctx context.Context, img []byte) (Result, error)
	// Detect: faces in img, best first (empty = none found).
	Detect(ctx context.Context, img []byte) ([]Face, error)
	// ModelID: stable id of the age/gender models incl. a sha prefix (cache key), e.g. "fairface-vit-1a2b3c4d".
	ModelID() string
}

func decodeImage(img []byte) (image.Image, error) {
	src, _, err := image.Decode(bytes.NewReader(img))
	if err != nil {
		return nil, fmt.Errorf("face: decode image: %w", err)
	}
	if b := src.Bounds(); b.Dx() < 1 || b.Dy() < 1 {
		return nil, errors.New("face: empty image")
	}
	return src, nil
}

// Preprocess decodes img, takes its centred square (what the app shows), resizes it to 224×224 (bilinear,
// transparent areas on white) and returns the classifier input: NCHW float32, RGB, (v/255 − 0.5) / 0.5.
func Preprocess(img []byte) ([]float32, error) {
	src, err := decodeImage(img)
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	n := min(b.Dx(), b.Dy())
	sq := image.Rect(0, 0, n, n).Add(image.Pt(b.Min.X+(b.Dx()-n)/2, b.Min.Y+(b.Dy()-n)/2))
	dst := image.NewRGBA(image.Rect(0, 0, Size, Size))
	stddraw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, stddraw.Src)
	draw.BiLinear.Scale(dst, dst.Bounds(), src, sq, draw.Over, nil)
	const plane = Size * Size
	out := make([]float32, 3*plane)
	for y := 0; y < Size; y++ {
		row := dst.Pix[y*dst.Stride:]
		for x := 0; x < Size; x++ {
			p := row[x*4:]
			i := y*Size + x
			out[i] = float32(p[0])/127.5 - 1
			out[plane+i] = float32(p[1])/127.5 - 1
			out[2*plane+i] = float32(p[2])/127.5 - 1
		}
	}
	return out, nil
}

// PreprocessDetect decodes img and returns the detector input (NCHW float32, BGR, raw 0..255): the image scaled to
// fit 640×640 (aspect kept, padded black right/bottom) and the scale factor (detector pixels per image pixel).
func PreprocessDetect(img []byte) ([]float32, float64, error) {
	src, err := decodeImage(img)
	if err != nil {
		return nil, 0, err
	}
	b := src.Bounds()
	scale := float64(DetSize) / float64(max(b.Dx(), b.Dy()))
	w, h := max(1, int(math.Round(float64(b.Dx())*scale))), max(1, int(math.Round(float64(b.Dy())*scale)))
	dst := image.NewRGBA(image.Rect(0, 0, DetSize, DetSize))
	stddraw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.Black}, image.Point{}, stddraw.Src)
	draw.BiLinear.Scale(dst, image.Rect(0, 0, w, h), src, b, draw.Over, nil)
	const plane = DetSize * DetSize
	out := make([]float32, 3*plane)
	for y := 0; y < DetSize; y++ {
		row := dst.Pix[y*dst.Stride:]
		for x := 0; x < DetSize; x++ {
			p := row[x*4:]
			i := y*DetSize + x
			out[i], out[plane+i], out[2*plane+i] = float32(p[2]), float32(p[1]), float32(p[0])
		}
	}
	return out, scale, nil
}

// decode turns the classifier outputs (softmax over AgeBrackets, softmax female/male) into a Result.
func decode(ages []float32, female, male float32) (Result, error) {
	if len(ages) != len(AgeBrackets) {
		return Result{}, errors.New("face: invalid model output")
	}
	best := 0
	for i, v := range append(ages, female, male) {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return Result{}, errors.New("face: invalid model output")
		}
		if i < len(ages) && v > ages[best] {
			best = i
		}
	}
	r := Result{AgeBracket: AgeBrackets[best], Gender: "m", GenderConf: float64(male)}
	if female > male {
		r.Gender, r.GenderConf = "f", float64(female)
	}
	return r, nil
}

// detOutput: raw YuNet outputs of one stride (per anchor: cls, obj, 4 box values, 10 landmark values).
type detOutput struct {
	stride    int
	cls, obj  []float32
	bbox, kps []float32
}

// detection thresholds (OpenCV defaults for YuNet)
const (
	detScore = 0.6
	detNMS   = 0.3
)

// decodeDetections turns the YuNet outputs into faces in image pixels (detector pixels / scale), best first.
func decodeDetections(outs []detOutput, scale float64) []Face {
	var faces []Face
	for _, o := range outs {
		cols := DetSize / o.stride
		for i := range o.cls {
			cls, obj := clamp01(float64(o.cls[i])), clamp01(float64(o.obj[i]))
			score := math.Sqrt(cls * obj)
			if score < detScore {
				continue
			}
			r, c, s := float64(i/cols), float64(i%cols), float64(o.stride)
			b := o.bbox[i*4 : i*4+4]
			cx, cy := (c+float64(b[0]))*s, (r+float64(b[1]))*s
			w, h := math.Exp(float64(b[2]))*s, math.Exp(float64(b[3]))*s
			f := Face{X: (cx - w/2) / scale, Y: (cy - h/2) / scale, W: w / scale, H: h / scale, Score: score}
			for k := 0; k < 5; k++ {
				f.Landmarks[k] = [2]float64{(float64(o.kps[i*10+2*k]) + c) * s / scale, (float64(o.kps[i*10+2*k+1]) + r) * s / scale}
			}
			faces = append(faces, f)
		}
	}
	sort.SliceStable(faces, func(i, j int) bool { return faces[i].Score > faces[j].Score })
	var keep []Face
	for _, f := range faces {
		ok := true
		for _, k := range keep {
			if iou(f, k) > detNMS {
				ok = false
				break
			}
		}
		if ok {
			keep = append(keep, f)
		}
	}
	return keep
}

func iou(a, b Face) float64 {
	x1, y1 := math.Max(a.X, b.X), math.Max(a.Y, b.Y)
	x2, y2 := math.Min(a.X+a.W, b.X+b.W), math.Min(a.Y+a.H, b.Y+b.H)
	inter := math.Max(0, x2-x1) * math.Max(0, y2-y1)
	if u := a.W*a.H + b.W*b.H - inter; u > 0 {
		return inter / u
	}
	return 0
}

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }

// session is one loaded set of models (real: ONNX Runtime; tests: fake).
type session interface {
	// classify takes the Preprocess output and returns the age softmax and the gender softmax (female, male).
	classify(x []float32) (ages []float32, female, male float32, err error)
	// detect takes the PreprocessDetect output and returns the raw detector outputs.
	detect(x []float32) ([]detOutput, error)
	destroy()
}

type sessionFactory func() (session, error)

// lazyAnalyzer creates the sessions on first use and destroys them after idle without calls.
type lazyAnalyzer struct {
	id         string
	newSession sessionFactory
	idle       time.Duration

	mu      sync.Mutex // serialises inference (the sessions reuse their tensors) and guards the fields below
	sess    session
	lastUse time.Time
	timer   *time.Timer
	closed  bool
	loads   int // number of session creations (tests)
}

func newLazy(id string, f sessionFactory, idle time.Duration) *lazyAnalyzer {
	if idle <= 0 {
		idle = DefaultIdleTimeout
	}
	return &lazyAnalyzer{id: id, newSession: f, idle: idle}
}

func (a *lazyAnalyzer) ModelID() string { return a.id }

func (a *lazyAnalyzer) Analyze(ctx context.Context, img []byte) (Result, error) {
	x, err := Preprocess(img)
	if err != nil {
		return Result{}, err
	}
	var ages []float32
	var female, male float32
	if err := a.with(ctx, func(s session) (e error) { ages, female, male, e = s.classify(x); return }); err != nil {
		return Result{}, err
	}
	return decode(ages, female, male)
}

func (a *lazyAnalyzer) Detect(ctx context.Context, img []byte) ([]Face, error) {
	x, scale, err := PreprocessDetect(img)
	if err != nil {
		return nil, err
	}
	var outs []detOutput
	if err := a.with(ctx, func(s session) (e error) { outs, e = s.detect(x); return }); err != nil {
		return nil, err
	}
	return decodeDetections(outs, scale), nil
}

// with runs fn on the (lazily created) sessions.
func (a *lazyAnalyzer) with(ctx context.Context, fn func(session) error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.closed {
		return fmt.Errorf("%w: analyzer closed", ErrUnavailable)
	}
	if a.sess == nil {
		start := time.Now()
		s, err := a.newSession()
		if err != nil {
			return err
		}
		a.sess, a.loads = s, a.loads+1
		slog.Debug("face models loaded", "model", a.id, "dur", time.Since(start))
	}
	a.lastUse = time.Now()
	if a.timer == nil {
		a.timer = time.AfterFunc(a.idle, a.unloadIfIdle)
	}
	if err := fn(a.sess); err != nil {
		return fmt.Errorf("face: inference: %w", err)
	}
	return nil
}

// unloadIfIdle (timer): destroys the session when it was not used for a.idle, otherwise re-arms the timer.
func (a *lazyAnalyzer) unloadIfIdle() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sess == nil || a.closed {
		a.timer = nil
		return
	}
	if rest := a.idle - time.Since(a.lastUse); rest > 0 {
		a.timer.Reset(rest)
		return
	}
	a.sess.destroy()
	a.sess, a.timer = nil, nil
	slog.Debug("face model unloaded (idle)", "model", a.id)
}

// loaded reports whether a session is currently held (tests).
func (a *lazyAnalyzer) loaded() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sess != nil
}

// Close releases the session; later Analyze calls return ErrUnavailable.
func (a *lazyAnalyzer) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	if a.timer != nil {
		a.timer.Stop()
		a.timer = nil
	}
	if a.sess != nil {
		a.sess.destroy()
		a.sess = nil
		slog.Debug("face model unloaded (close)", "model", a.id)
	}
	return nil
}

// files: model paths of a model directory.
type files struct{ age, gender, detector, lib string }

// checkFiles verifies that dir contains the models and an ELF shared library (cheap: nothing is loaded yet) and
// returns the paths and the model id.
func checkFiles(dir string) (files, string, error) {
	f := files{filepath.Join(dir, AgeModelFile), filepath.Join(dir, GenderModelFile), filepath.Join(dir, DetectorFile), filepath.Join(dir, LibFile)}
	lib, err := os.Open(f.lib)
	if err != nil {
		return f, "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer lib.Close()
	magic := make([]byte, 4)
	if _, err := io.ReadFull(lib, magic); err != nil || string(magic) != "\x7fELF" {
		return f, "", fmt.Errorf("%w: %s is not a shared library", ErrUnavailable, f.lib)
	}
	if _, err := os.Stat(f.detector); err != nil {
		return f, "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	id, err := modelID(f.age, f.gender)
	if err != nil {
		return f, "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return f, id, nil
}

// modelID hashes the age + gender models: "fairface-vit-<sha8>" (the detector doesn't change the estimates).
func modelID(paths ...string) (string, error) {
	h := sha256.New()
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			return "", err
		}
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return "", err
		}
	}
	return modelBase + "-" + hex.EncodeToString(h.Sum(nil))[:8], nil
}
