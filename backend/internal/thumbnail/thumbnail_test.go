package thumbnail

import (
	"bytes"
	"crypto/rand"
	"image"
	"image/color/palette"
	"image/gif"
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
