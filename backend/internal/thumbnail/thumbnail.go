package thumbnail

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"errors"
	"image"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"strconv"

	_ "golang.org/x/image/webp"
)

// Widths are the cached sizes; a request snaps up to the next one, a narrower original is re-encoded only if that shrinks it, and anything wider gets the original.
// The two larger steps cover phone posters and album covers at 3x.
var widths = []int{96, 192, 384, 576, 960}

// maxPixels bounds the decoded original (about 100 MB as 8-bit RGBA); larger images are served as they are.
const maxPixels = 25_000_000

// building caps concurrent decodes so a cold grid of covers cannot exhaust a small server's memory.
var building = make(chan struct{}, 2)

var errNoThumbnail = errors.New("thumbnail: the original is served")

// Serve writes the image, or for ?w= a cached copy at most that wide, stored in cache as key.w<size>.
// It reports false when the file is not a JPEG, PNG, WebP, or GIF image.
func Serve(w http.ResponseWriter, r *http.Request, file *os.File, cache *os.Root, key string) bool {
	if contentType(file) == "" {
		return false
	}
	if width := snap(r.URL.Query().Get("w")); width > 0 {
		if thumb, err := cached(file, cache, key+".w"+strconv.Itoa(width), width); err == nil {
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

// cached returns the thumbnail, rebuilding it whenever the source's modification time differs from the one it was built from.
func cached(source *os.File, cache *os.Root, name string, width int) (*os.File, error) {
	info, err := source.Stat()
	if err != nil {
		return nil, err
	}
	// An empty cache file records that this width serves the original, so warm requests neither re-encode nor keep a copy.
	fresh := func() (*os.File, error) {
		thumb, err := cache.Open(name)
		if err != nil {
			return nil, err
		}
		if stat, err := thumb.Stat(); err == nil && stat.ModTime().Equal(info.ModTime()) {
			if stat.Size() > 0 {
				return thumb, nil
			}
			err = errNoThumbnail
		}
		thumb.Close()
		return nil, cmp.Or(err, os.ErrNotExist)
	}
	if thumb, err := fresh(); err == nil || err == errNoThumbnail {
		return thumb, err
	}
	config, format, err := image.DecodeConfig(io.NewSectionReader(source, 0, info.Size()))
	// Re-encoding a narrow GIF would keep only the first frame of an animation, so it is served as it is.
	if err != nil || config.Width*config.Height > maxPixels || (format == "gif" && config.Width <= width) {
		return nil, errNoThumbnail
	}
	width = min(width, config.Width)
	building <- struct{}{}
	defer func() { <-building }()
	if thumb, err := fresh(); err == nil || err == errNoThumbnail {
		return thumb, err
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
	small := img
	if width < config.Width {
		small = shrink(img, width)
	}
	// JPEG has no alpha channel, so artwork with transparency stays PNG instead of turning black.
	var encoded bytes.Buffer
	if opaque, ok := img.(interface{ Opaque() bool }); ok && !opaque.Opaque() {
		err = png.Encode(&encoded, small)
	} else {
		err = jpeg.Encode(&encoded, small, &jpeg.Options{Quality: 85})
	}
	original := width == config.Width && int64(encoded.Len()) >= info.Size()
	if original {
		encoded.Reset()
	}
	if err == nil {
		_, err = io.Copy(out, &encoded)
	}
	if closeErr := out.Close(); err != nil || closeErr != nil {
		return nil, errors.Join(err, closeErr)
	}
	if err := cache.Chtimes(temporary, info.ModTime(), info.ModTime()); err != nil {
		return nil, err
	}
	if err := cache.Rename(temporary, name); err != nil || original {
		return nil, cmp.Or(err, errNoThumbnail)
	}
	return cache.Open(name)
}

// shrink averages each block of source pixels into one output pixel, converting one band of source rows at a time.
func shrink(src image.Image, width int) *image.RGBA {
	bounds := src.Bounds()
	sw, sh := bounds.Dx(), bounds.Dy()
	height := max(1, sh*width/sw)
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	band := image.NewRGBA(image.Rect(0, 0, sw, sh/height+1))
	for y := range height {
		y0 := sh * y / height
		y1 := max(sh*(y+1)/height, y0+1)
		draw.Draw(band, image.Rect(0, 0, sw, y1-y0), src, image.Pt(bounds.Min.X, bounds.Min.Y+y0), draw.Src)
		for x := range width {
			x0 := sw * x / width
			x1 := max(sw*(x+1)/width, x0+1)
			var sum [4]int
			for by := range y1 - y0 {
				row := band.Pix[by*band.Stride:]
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
