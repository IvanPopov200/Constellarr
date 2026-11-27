package thumbnail

import (
	"crypto/rand"
	"errors"
	"image"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"strconv"
)

// Widths are the cached sizes; a request snaps up to the next one and anything wider gets the original.
var widths = []int{96, 192, 384}

const maxPixels = 50_000_000

var errNoThumbnail = errors.New("thumbnail: the original is served")

// Serve writes the image, or for ?w= a cached JPEG copy at most that wide, stored in cache as key.w<size>.jpg.
// It reports false when the file is not a JPEG, PNG, WebP, or GIF image.
func Serve(w http.ResponseWriter, r *http.Request, file *os.File, cache *os.Root, key string) bool {
	if contentType(file) == "" {
		return false
	}
	if width := snap(r.URL.Query().Get("w")); width > 0 {
		if thumb, err := cached(file, cache, key+".w"+strconv.Itoa(width)+".jpg", width); err == nil {
			defer thumb.Close()
			file = thumb
		}
	}
	info, err := file.Stat()
	if err != nil {
		return false
	}
	w.Header().Set("Content-Type", contentType(file))
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", info.ModTime(), file)
	return true
}

func contentType(file *os.File) string {
	head := make([]byte, 512)
	count, _ := file.ReadAt(head, 0)
	switch kind := http.DetectContentType(head[:count]); kind {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return kind
	}
	return ""
}

func snap(raw string) int {
	requested, err := strconv.Atoi(raw)
	if err != nil || requested <= 0 {
		return 0
	}
	for _, width := range widths {
		if requested <= width {
			return width
		}
	}
	return 0
}

// cached returns the thumbnail, rebuilding it when the source is newer.
func cached(source *os.File, cache *os.Root, name string, width int) (*os.File, error) {
	info, err := source.Stat()
	if err != nil {
		return nil, err
	}
	if thumb, err := cache.Open(name); err == nil {
		if stat, err := thumb.Stat(); err == nil && !stat.ModTime().Before(info.ModTime()) {
			return thumb, nil
		}
		thumb.Close()
	}
	config, _, err := image.DecodeConfig(io.NewSectionReader(source, 0, info.Size()))
	if err != nil || config.Width <= width || config.Width*config.Height > maxPixels {
		return nil, errNoThumbnail
	}
	img, _, err := image.Decode(io.NewSectionReader(source, 0, info.Size()))
	if err != nil {
		return nil, err
	}
	temporary := name + "." + rand.Text() + ".tmp"
	out, err := cache.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	defer cache.Remove(temporary)
	encodeErr := jpeg.Encode(out, shrink(img, width), &jpeg.Options{Quality: 85})
	if closeErr := out.Close(); encodeErr != nil || closeErr != nil {
		return nil, errors.Join(encodeErr, closeErr)
	}
	if err := cache.Rename(temporary, name); err != nil {
		return nil, err
	}
	return cache.Open(name)
}

// shrink averages each block of source pixels into one output pixel.
func shrink(src image.Image, width int) *image.RGBA {
	bounds := src.Bounds()
	full := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(full, full.Rect, src, bounds.Min, draw.Src)
	sw, sh := full.Rect.Dx(), full.Rect.Dy()
	height := max(1, sh*width/sw)
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		y0 := sh * y / height
		y1 := max(sh*(y+1)/height, y0+1)
		for x := range width {
			x0 := sw * x / width
			x1 := max(sw*(x+1)/width, x0+1)
			var sum [4]int
			for sy := y0; sy < y1; sy++ {
				row := full.Pix[sy*full.Stride:]
				for sx := x0; sx < x1; sx++ {
					for c := range 4 {
						sum[c] += int(row[sx*4+c])
					}
				}
			}
			count := (y1 - y0) * (x1 - x0)
			for c := range 4 {
				out.Pix[y*out.Stride+x*4+c] = uint8(sum[c] / count)
			}
		}
	}
	return out
}
