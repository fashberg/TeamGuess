package api

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func pngBytes(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// Image editor: an upload may carry the unedited original and the editor state; both come back via
// /api/uploads/source|original (own tenant only), never via the media proxy.
func TestUploadKeepsOriginalForEditing(t *testing.T) {
	r := newReportEnv(t)
	c := r.creatorCookie()
	form := func(withOriginal bool) mtMultipart {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("file", "edited.png")
		_, _ = fw.Write(pngBytes(300, 200))
		if withOriginal {
			ow, _ := mw.CreateFormFile("original", "original.png")
			_, _ = ow.Write(pngBytes(640, 480))
			_ = mw.WriteField("edit", `{"v":1,"ratio":"3:2"}`)
		}
		_ = mw.Close()
		return mtMultipart{buf: &buf, ct: mw.FormDataContentType()}
	}
	up := r.do("POST", "/api/uploads", form(true), c)
	key, _ := up.body["key"].(string)
	if up.code != 200 || key == "" {
		t.Fatalf("upload: %d %v", up.code, up.body)
	}
	src := r.do("GET", "/api/uploads/source?key="+key, nil, c)
	if src.code != 200 || src.body["original"] != true {
		t.Fatalf("source: %d %v", src.code, src.body)
	}
	if e, _ := src.body["edit"].(map[string]any); e["ratio"] != "3:2" {
		t.Fatalf("edit state: %v", src.body["edit"])
	}
	orig := r.raw("GET", "/api/uploads/original?key="+key, "", nil, c)
	if orig.Code != 200 || orig.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("original: %d", orig.Code)
	}
	if cfg, _, err := image.DecodeConfig(orig.Body); err != nil || cfg.Width != 640 {
		t.Fatalf("original size: %+v %v", cfg, err)
	}
	// sidecars are not served by the media proxy; other tenants and sidecar keys are refused
	base := key[:len(key)-len(".jpg")]
	if res := r.raw("GET", "/api/media/"+base+".orig.jpg", "", nil, c); res.Code != http.StatusNotFound {
		t.Fatalf("media proxy original: %d", res.Code)
	}
	if res := r.raw("GET", "/api/media/"+base+".edit.json", "", nil, c); res.Code != http.StatusNotFound {
		t.Fatalf("media proxy edit: %d", res.Code)
	}
	if res := r.do("GET", "/api/uploads/source?key="+uuid.NewString()+"/uploads/x.jpg", nil, c); res.code != http.StatusForbidden {
		t.Fatalf("foreign key: %d", res.code)
	}
	if res := r.do("GET", "/api/uploads/source?key="+base+".orig.jpg", nil, c); res.code != http.StatusForbidden {
		t.Fatalf("sidecar key: %d", res.code)
	}
	// a plain upload has no original
	plain := r.do("POST", "/api/uploads", form(false), c)
	pk, _ := plain.body["key"].(string)
	if src := r.do("GET", "/api/uploads/source?key="+pk, nil, c); src.code != 200 || src.body["original"] != false {
		t.Fatalf("plain source: %d %v", src.code, src.body)
	}
	if res := r.raw("GET", "/api/uploads/original?key="+pk, "", nil, c); res.Code != http.StatusNotFound {
		t.Fatalf("plain original: %d", res.Code)
	}
}
