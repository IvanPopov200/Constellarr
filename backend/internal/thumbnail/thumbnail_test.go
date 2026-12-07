package thumbnail

import (
	"bytes"
	"crypto/rand"
	"image"
	"image/color"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// A GIF narrower than the requested thumbnail may be animated, so it is served whole rather than as a smaller first frame.
func TestNarrowGIFIsServedWhole(t *testing.T) {
	frame := image.NewPaletted(image.Rect(0, 0, 300, 450), palette.Plan9)
	_, _ = rand.Read(frame.Pix)
	var animated bytes.Buffer
	if err := gif.EncodeAll(&animated, &gif.GIF{Image: []*image.Paletted{frame, frame}, Delay: []int{50, 50}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "art.image"), animated.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(filepath.Join(dir, "art.image"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	cache, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	response := httptest.NewRecorder()
	if !Serve(response, httptest.NewRequest("GET", "/?w=384", nil), file, cache, "art") || !bytes.Equal(response.Body.Bytes(), animated.Bytes()) {
		t.Fatalf("w=384 of a 300px animated GIF = %d bytes %q; want the %d byte original", response.Body.Len(), response.Header().Get("Content-Type"), animated.Len())
	}
}

// Phones ask for up to 3x a cover's width, so requests up to 960 get the next cached step and only wider ones get the original.
func TestPhoneWidthsSnapToLargerSteps(t *testing.T) {
	original := image.NewRGBA(image.Rect(0, 0, 1200, 1800))
	draw.Draw(original, original.Bounds(), image.NewUniform(color.RGBA{R: 200, A: 255}), image.Point{}, draw.Src)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, original); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cover.image"), encoded.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	cache, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	for request, want := range map[string]int{"480": 576, "900": 960, "1000": 1200} {
		file, err := os.Open(filepath.Join(dir, "cover.image"))
		if err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		Serve(response, httptest.NewRequest("GET", "/?w="+request, nil), file, cache, "cover")
		file.Close()
		config, _, err := image.DecodeConfig(response.Body)
		if err != nil || config.Width != want {
			t.Fatalf("w=%s served %d px wide, %v; want %d", request, config.Width, err, want)
		}
	}
}

// An original that re-encoding cannot shrink is served as it is, and each width remembers that with an empty file instead of a copy.
func TestServedOriginalIsRememberedWithoutACopy(t *testing.T) {
	noisy := image.NewRGBA(image.Rect(0, 0, 550, 800))
	_, _ = rand.Read(noisy.Pix)
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, noisy, &jpeg.Options{Quality: 40}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "poster.image"), encoded.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	cache, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	for _, request := range []string{"480", "900", "480"} {
		file, err := os.Open(filepath.Join(dir, "poster.image"))
		if err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		Serve(response, httptest.NewRequest("GET", "/?w="+request, nil), file, cache, "poster")
		file.Close()
		if !bytes.Equal(response.Body.Bytes(), encoded.Bytes()) {
			t.Fatalf("w=%s served %d bytes; want the %d byte original", request, response.Body.Len(), encoded.Len())
		}
	}
	for _, name := range []string{"poster.w576", "poster.w960"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Size() != 0 {
			t.Fatalf("%s = %v, %v; want an empty marker", name, info, err)
		}
	}
}
