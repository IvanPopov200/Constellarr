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
	"strings"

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

// Serve writes the image, or for ?w= a cached copy at most that wide, stored in cache as key.w<width>.<source bytes>.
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

// cached returns the thumbnail, rebuilding it when the source's size or modification time differs from the one it was built from.
func cached(source *os.File, cache *os.Root, name string, width int) (*os.File, error) {
	info, err := source.Stat()
	if err != nil {
		return nil, err
	}
	// The name carries the source size and the file its modification time, so a replaced original misses the cache.
	base := name
	name += "." + strconv.FormatInt(info.Size(), 10)
	// An empty cache file records that this width serves the original, so warm requests neither re-encode nor keep a copy.
	fresh := func() (*os.File, error) {
		thumb, err := cache.Open(name)
		if err != nil {
			return nil, err
		}
		stat, err := thumb.Stat()
		switch {
		case err != nil || !stat.ModTime().Equal(info.ModTime()):
			thumb.Close()
			return nil, os.ErrNotExist
		case stat.Size() == 0:
			thumb.Close()
			return nil, errNoThumbnail
		}
		return thumb, nil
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
	out, err := cache.OpenFile(temporary, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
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
	if err == nil {
		err = cache.Chtimes(temporary, info.ModTime(), info.ModTime())
	}
	if err == nil {
		err = cache.Rename(temporary, name)
	}
	if err == nil {
		prune(cache, base, name)
	}
	// The open file is served rather than the name, which a concurrent build may already have replaced.
	if err == nil && !original {
		_, err = out.Seek(0, io.SeekStart)
	}
	if err != nil || original {
		out.Close()
		return nil, cmp.Or(err, errNoThumbnail)
	}
	return out, nil
}

// prune removes this width's entries for earlier versions of the original, including names from before sizes were added; open readers keep their files.
func prune(cache *os.Root, base, keep string) {
	dir, err := cache.Open(".")
	if err != nil {
		return
	}
	defer dir.Close()
	names, _ := dir.Readdirnames(-1)
	for _, name := range names {
		size, versioned := strings.CutPrefix(name, base+".")
		if name != keep && (name == base || versioned && size != "" && strings.Trim(size, "0123456789") == "") {
			_ = cache.Remove(name)
		}
	}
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
