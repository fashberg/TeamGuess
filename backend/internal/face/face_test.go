package face

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func solid(w, h int, c color.Color) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	return img
}

func TestPreprocessSolidColor(t *testing.T) {
	const r, g, b = 200, 10, 128
	for _, size := range []int{20, Size, 640} { // upscale, identity, downscale
		x, err := Preprocess(encodePNG(t, solid(size, size, color.RGBA{r, g, b, 255})))
		if err != nil {
			t.Fatal(err)
		}
		if len(x) != 3*Size*Size {
			t.Fatalf("len = %d, want %d", len(x), 3*Size*Size)
		}
		// RGB planes normalised to -1..1
		for c, v := range []float32{r, g, b} {
			want := v/127.5 - 1
			for _, i := range []int{0, Size*(Size/2) + Size/2, Size*Size - 1} {
				if got := x[c*Size*Size+i]; math.Abs(float64(got-want)) > 1e-5 {
					t.Fatalf("size %d plane %d idx %d: got %v want %v", size, c, i, got, want)
				}
			}
		}
	}
	// transparent pixels become white
	x, err := Preprocess(encodePNG(t, solid(8, 8, color.RGBA{})))
	if err != nil || x[0] != 1 || x[2*Size*Size] != 1 {
		t.Fatalf("transparent: %v %v", x[0], err)
	}
	// non-square: only the centred square counts (red margins left/right are cut off)
	img := image.NewRGBA(image.Rect(0, 0, 300, 100))
	for y := 0; y < 100; y++ {
		for xx := 0; xx < 300; xx++ {
			c := color.RGBA{0, 0, 255, 255}
			if xx < 100 || xx >= 200 {
				c = color.RGBA{255, 0, 0, 255}
			}
			img.Set(xx, y, c)
		}
	}
	if x, err = Preprocess(encodePNG(t, img)); err != nil || x[0] > -0.9 || x[2*Size*Size] < 0.9 {
		t.Fatalf("centre square: R %v B %v %v", x[0], x[2*Size*Size], err)
	}
}

func TestPreprocessDetect(t *testing.T) {
	x, scale, err := PreprocessDetect(encodePNG(t, solid(320, 160, color.RGBA{10, 20, 30, 255})))
	if err != nil || scale != 2 || len(x) != 3*DetSize*DetSize {
		t.Fatalf("scale %v len %d %v", scale, len(x), err)
	}
	const plane = DetSize * DetSize
	if x[0] != 30 || x[plane] != 20 || x[2*plane] != 10 { // BGR raw values
		t.Fatalf("BGR: %v %v %v", x[0], x[plane], x[2*plane])
	}
	if x[DetSize*(DetSize-1)] != 0 { // padded bottom
		t.Fatalf("padding: %v", x[DetSize*(DetSize-1)])
	}
}

func TestPreprocessErrors(t *testing.T) {
	if _, err := Preprocess([]byte("not an image")); err == nil {
		t.Fatal("expected decode error")
	}
}

func TestDecode(t *testing.T) {
	ages := func(i int) []float32 {
		v := make([]float32, len(AgeBrackets))
		for j := range v {
			v[j] = 0.01
		}
		v[i] = 0.9
		return v
	}
	cases := []struct {
		ages         []float32
		female, male float32
		want         Result
	}{
		{ages(3), 0.9875, 0.0125, Result{"20-29", "f", 0.9875}},
		{ages(5), 0.0056, 0.9944, Result{"40-49", "m", 0.9944}},
		{ages(4), 0.5, 0.5, Result{"30-39", "m", 0.5}},
		{ages(0), 0.3, 0.7, Result{"0-2", "m", 0.7}},
		{ages(8), 0.6, 0.4, Result{"70+", "f", 0.6}},
	}
	for _, c := range cases {
		got, err := decode(c.ages, c.female, c.male)
		if err != nil || got.AgeBracket != c.want.AgeBracket || got.Gender != c.want.Gender || math.Abs(got.GenderConf-c.want.GenderConf) > 1e-6 {
			t.Errorf("decode(%v,%v) = %+v %v, want %+v", c.female, c.male, got, err, c.want)
		}
	}
	if _, err := decode(ages(1), float32(math.NaN()), 0.5); err == nil {
		t.Error("expected error for NaN")
	}
	if _, err := decode([]float32{1}, 0.5, 0.5); err == nil {
		t.Error("expected error for a wrong output size")
	}
}

// One anchor of the stride-32 grid decodes to a box/landmarks in image pixels; overlapping weaker boxes are dropped.
func TestDecodeDetections(t *testing.T) {
	mk := func(stride int) detOutput {
		n := (DetSize / stride) * (DetSize / stride)
		return detOutput{stride: stride, cls: make([]float32, n), obj: make([]float32, n), bbox: make([]float32, 4*n), kps: make([]float32, 10*n)}
	}
	o := mk(32)
	i := 5*20 + 7 // row 5, col 7
	o.cls[i], o.obj[i] = 0.9, 0.9
	o.bbox[4*i+2], o.bbox[4*i+3] = float32(math.Log(4)), float32(math.Log(5)) // w = 4·32, h = 5·32
	o.kps[10*i], o.kps[10*i+1] = 0.5, 0.25
	j := i + 1 // neighbour: weaker, overlapping → suppressed
	o.cls[j], o.obj[j] = 0.7, 0.7
	o.bbox[4*j+2], o.bbox[4*j+3] = float32(math.Log(4)), float32(math.Log(5))
	k := 0 // below threshold
	o.cls[k], o.obj[k] = 0.5, 0.5
	faces := decodeDetections([]detOutput{mk(8), mk(16), o}, 2)
	if len(faces) != 1 {
		t.Fatalf("faces = %+v", faces)
	}
	f := faces[0]
	// centre (7·32, 5·32) = (224, 160), size 128×160 → box (160, 80, 128, 160) in detector px → /2
	if math.Abs(f.X-80) > 1e-4 || math.Abs(f.Y-40) > 1e-4 || math.Abs(f.W-64) > 1e-4 || math.Abs(f.H-80) > 1e-4 || math.Abs(f.Score-0.9) > 1e-4 {
		t.Fatalf("face = %+v", f)
	}
	if math.Abs(f.Landmarks[0][0]-(7.5*32/2)) > 1e-6 || math.Abs(f.Landmarks[0][1]-(5.25*32/2)) > 1e-6 {
		t.Fatalf("landmark = %v", f.Landmarks[0])
	}
}

// fakeSession counts creations/destructions.
type fakeSession struct{ destroyed *atomic.Int32 }

func (f fakeSession) classify([]float32) ([]float32, float32, float32, error) {
	return []float32{0, 0, 0, 0.1, 0.8, 0.1, 0, 0, 0}, 0.1, 0.9, nil
}
func (f fakeSession) detect([]float32) ([]detOutput, error) { return nil, nil }
func (f fakeSession) destroy()                              { f.destroyed.Add(1) }

func TestLazyLoadAndIdleUnload(t *testing.T) {
	var created, destroyed atomic.Int32
	a := newLazy("test", func() (session, error) {
		created.Add(1)
		return fakeSession{&destroyed}, nil
	}, 80*time.Millisecond)
	img := encodePNG(t, solid(10, 10, color.Gray{128}))

	if a.loaded() || created.Load() != 0 {
		t.Fatal("session must not be created before the first Analyze")
	}
	r, err := a.Analyze(context.Background(), img)
	if err != nil || r != (Result{"30-39", "m", float64(float32(0.9))}) {
		t.Fatalf("Analyze = %+v %v", r, err)
	}
	// continuous use keeps the session alive (and reuses it)
	for range 5 {
		time.Sleep(30 * time.Millisecond)
		if _, err := a.Analyze(context.Background(), img); err != nil {
			t.Fatal(err)
		}
	}
	if created.Load() != 1 || destroyed.Load() != 0 || !a.loaded() {
		t.Fatalf("while busy: created %d destroyed %d", created.Load(), destroyed.Load())
	}
	// idle → unloaded
	deadline := time.Now().Add(2 * time.Second)
	for a.loaded() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if a.loaded() || destroyed.Load() != 1 {
		t.Fatalf("not unloaded after idle: destroyed %d", destroyed.Load())
	}
	// next call loads again
	if _, err := a.Analyze(context.Background(), img); err != nil || created.Load() != 2 {
		t.Fatalf("reload: %v created %d", err, created.Load())
	}
	// Close releases immediately and disables the analyzer
	_ = a.Close()
	if a.loaded() || destroyed.Load() != 2 {
		t.Fatalf("Close: destroyed %d", destroyed.Load())
	}
	if _, err := a.Analyze(context.Background(), img); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("after Close: %v", err)
	}
	time.Sleep(150 * time.Millisecond) // timer must not double-destroy
	if destroyed.Load() != 2 {
		t.Fatalf("double destroy: %d", destroyed.Load())
	}
}

func TestLazyFactoryError(t *testing.T) {
	a := newLazy("test", func() (session, error) { return nil, ErrUnavailable }, time.Minute)
	if _, err := a.Analyze(context.Background(), encodePNG(t, solid(4, 4, color.Black))); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if a.loaded() {
		t.Fatal("no session expected")
	}
}

func modelDir() string {
	if d := os.Getenv("FACE_MODEL_DIR"); d != "" {
		return d
	}
	return "../../third_party/agegender"
}

func TestLoadMissing(t *testing.T) {
	if _, err := Load(t.TempDir()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}

// TestModel runs the real model when it is available (vendored in third_party/agegender; FACE_MODEL_DIR overrides).
// Optional: FACE_TEST_IMAGES=<dir with *.jpg/*.png photos> logs the estimates and detected faces for manual checks.
func TestModel(t *testing.T) {
	an, err := Load(modelDir())
	if errors.Is(err, ErrUnavailable) {
		t.Skipf("model not available: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	a := an.(*lazyAnalyzer)
	defer a.Close()
	if !strings.HasPrefix(a.ModelID(), modelBase+"-") || len(a.ModelID()) != len(modelBase)+9 {
		t.Fatalf("ModelID = %q", a.ModelID())
	}
	if a.loaded() {
		t.Fatal("Load must not create the session")
	}
	check := func(r Result) {
		t.Helper()
		if !slices.Contains(AgeBrackets, r.AgeBracket) || (r.Gender != "m" && r.Gender != "f") || r.GenderConf < 0.5 || r.GenderConf > 1 {
			t.Fatalf("invalid result %+v", r)
		}
	}
	// synthetic input (no face): the output must still be well-formed
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, solid(300, 300, color.RGBA{180, 140, 120, 255}), nil); err != nil {
		t.Fatal(err)
	}
	first, err := a.Analyze(context.Background(), buf.Bytes())
	if errors.Is(err, ErrUnavailable) {
		t.Skipf("onnxruntime not loadable here: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	check(first)
	// concurrent use is serialised internally and deterministic
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := a.Analyze(context.Background(), buf.Bytes())
			if err != nil || r != first {
				t.Errorf("concurrent Analyze: %+v %v (want %+v)", r, err, first)
			}
		}()
	}
	wg.Wait()
	// detection: a solid image has no face; the call shares the loaded sessions
	if fs, err := a.Detect(context.Background(), buf.Bytes()); err != nil || len(fs) != 0 {
		t.Fatalf("Detect on a solid image: %+v %v", fs, err)
	}
	// the real session can be released and re-created
	a.mu.Lock()
	a.sess.destroy()
	a.sess = nil
	a.mu.Unlock()
	if r, err := a.Analyze(context.Background(), buf.Bytes()); err != nil || r != first {
		t.Fatalf("after reload: %+v %v", r, err)
	}

	if dir := os.Getenv("FACE_TEST_IMAGES"); dir != "" {
		files, _ := filepath.Glob(filepath.Join(dir, "*.[jp][pn]g"))
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			r, err := a.Analyze(context.Background(), b)
			if err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			check(r)
			fs, _ := a.Detect(context.Background(), b)
			t.Logf("%s: %+v faces %+v", filepath.Base(f), r, fs)
		}
	}
}
