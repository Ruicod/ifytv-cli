package mediatool

import (
	"bufio"
	"context"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // decode GIF inputs
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// MaxImageEdge bounds every image dimension the tools read or write.
const MaxImageEdge = 16384

// Bound the decoded surface as well as each edge. This includes UHD 8K.
const maxImagePixels = 32 << 20

func validImageSize(w, h int) bool {
	return w > 0 && h > 0 && w <= MaxImageEdge && h <= MaxImageEdge && w*h <= maxImagePixels
}

// MaxResizeEdge matches the web's 放大 limit on the long edge.
const MaxResizeEdge = 4096

// LoadImage decodes PNG, JPEG and GIF with the standard library. WebP has no
// standard decoder, so it is converted to PNG with the local FFmpeg first.
func LoadImage(ctx context.Context, path string) (*image.NRGBA, error) {
	if strings.EqualFold(filepath.Ext(path), ".webp") {
		return loadViaFFmpeg(ctx, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fail("input_unreadable", "Cannot open the image %s.", filepath.Base(path))
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(bufio.NewReader(f))
	if err != nil {
		return nil, fail("invalid_image", "%s is not a PNG, JPEG, GIF or WebP image.", filepath.Base(path))
	}
	if !validImageSize(cfg.Width, cfg.Height) {
		return nil, fail("invalid_image", "%s must fit within %d pixels per edge and %d total pixels.", filepath.Base(path), MaxImageEdge, maxImagePixels)
	}
	if _, err := f.Seek(0, 0); err != nil {
		return nil, fail("input_unreadable", "Cannot read the image %s.", filepath.Base(path))
	}
	img, _, err := image.Decode(bufio.NewReader(f))
	if err != nil {
		return nil, fail("invalid_image", "Cannot decode the image %s.", filepath.Base(path))
	}
	return toNRGBA(img), nil
}

func loadViaFFmpeg(ctx context.Context, path string) (*image.NRGBA, error) {
	tools, err := FindTools()
	if err != nil {
		return nil, fail("webp_unsupported", "Reading WebP needs FFmpeg on PATH. Convert the image to PNG first.")
	}
	info, err := tools.Probe(ctx, path)
	if err != nil {
		return nil, err
	}
	if !info.HasVideo || !validImageSize(info.Width, info.Height) {
		return nil, fail("invalid_image", "%s must fit within %d pixels per edge and %d total pixels.", filepath.Base(path), MaxImageEdge, maxImagePixels)
	}
	dir, err := os.MkdirTemp("", "ifytv-webp-*")
	if err != nil {
		return nil, fail("output_unwritable", "Cannot create a temporary directory.")
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "decoded.png")
	if err := tools.run(ctx, "-i", fileArg(path), "-frames:v", "1", "-pix_fmt", "rgba", fileArg(out)); err != nil {
		return nil, err
	}
	return LoadImage(ctx, out)
}

func toNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok && n.Rect.Min == (image.Point{}) {
		return n
	}
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Rect, img, b.Min, draw.Src)
	return out
}

// SavePNG writes a new PNG file and never replaces an existing one.
func SavePNG(path string, img image.Image) error {
	if !strings.EqualFold(filepath.Ext(path), ".png") {
		return fail("invalid_output", "Image tools write PNG. Use an output path ending in .png.")
	}
	if err := ensureNew(path); err != nil {
		return err
	}
	temp, err := tempBeside(path)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(temp, os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		os.Remove(temp)
		return fail("output_unwritable", "Cannot write %s.", filepath.Base(path))
	}
	w := bufio.NewWriter(f)
	encodeErr := (&png.Encoder{CompressionLevel: png.DefaultCompression}).Encode(w, img)
	flushErr := w.Flush()
	syncErr := f.Sync()
	closeErr := f.Close()
	if encodeErr != nil || flushErr != nil || syncErr != nil || closeErr != nil {
		os.Remove(temp)
		return fail("output_unwritable", "Cannot write %s.", filepath.Base(path))
	}
	return publish(temp, path)
}

// pixelRect converts a normalized rectangle to whole pixels inside w×h.
func pixelRect(r Rect, w, h int) image.Rectangle {
	x0 := int(math.Round(r.X * float64(w)))
	y0 := int(math.Round(r.Y * float64(h)))
	x1 := int(math.Round((r.X + r.W) * float64(w)))
	y1 := int(math.Round((r.Y + r.H) * float64(h)))
	x0, y0 = clampInt(x0, 0, w-1), clampInt(y0, 0, h-1)
	x1, y1 = clampInt(x1, x0+1, w), clampInt(y1, y0+1, h)
	return image.Rect(x0, y0, x1, y1)
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Crop returns the normalized region of img, at least one pixel in each direction.
func Crop(img *image.NRGBA, r Rect) *image.NRGBA {
	return subImage(img, pixelRect(r, img.Rect.Dx(), img.Rect.Dy()))
}

func subImage(img *image.NRGBA, rect image.Rectangle) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(out, out.Rect, img, rect.Min, draw.Src)
	return out
}

// Rotate turns the image clockwise by 90, 180 or 270 degrees (-90 equals 270).
func Rotate(img *image.NRGBA, degrees int) (*image.NRGBA, error) {
	degrees = ((degrees % 360) + 360) % 360
	w, h := img.Rect.Dx(), img.Rect.Dy()
	var out *image.NRGBA
	switch degrees {
	case 90, 270:
		out = image.NewNRGBA(image.Rect(0, 0, h, w))
	case 180:
		out = image.NewNRGBA(image.Rect(0, 0, w, h))
	default:
		return nil, fail("invalid_rotation", "Rotate by 90, -90 (270) or 180 degrees.")
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch degrees {
			case 90:
				dx, dy = h-1-y, x
			case 180:
				dx, dy = w-1-x, h-1-y
			case 270:
				dx, dy = y, w-1-x
			}
			copy(out.Pix[out.PixOffset(dx, dy):out.PixOffset(dx, dy)+4], img.Pix[img.PixOffset(x, y):img.PixOffset(x, y)+4])
		}
	}
	return out, nil
}

// Flip mirrors the image horizontally ("h") or vertically ("v").
func Flip(img *image.NRGBA, axis string) (*image.NRGBA, error) {
	if axis != "h" && axis != "v" {
		return nil, fail("invalid_axis", "Flip with --axis h (mirror left-right) or v (upside down).")
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := w-1-x, y
			if axis == "v" {
				dx, dy = x, h-1-y
			}
			copy(out.Pix[out.PixOffset(dx, dy):out.PixOffset(dx, dy)+4], img.Pix[img.PixOffset(x, y):img.PixOffset(x, y)+4])
		}
	}
	return out, nil
}

// Tile is one piece of a split, numbered from 1 in reading order.
type Tile struct {
	Row, Col int
	Image    *image.NRGBA
}

// Split cuts the image at normalized vertical (xs) and horizontal (ys) lines.
func Split(img *image.NRGBA, xs, ys []float64) []Tile {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	edges := func(cuts []float64, size int) []int {
		out := []int{0}
		for _, cut := range cuts {
			p := int(math.Round(cut * float64(size)))
			if p > out[len(out)-1] && p < size {
				out = append(out, p)
			}
		}
		return append(out, size)
	}
	cols, rows := edges(xs, w), edges(ys, h)
	var tiles []Tile
	for r := 0; r+1 < len(rows); r++ {
		for c := 0; c+1 < len(cols); c++ {
			tiles = append(tiles, Tile{Row: r + 1, Col: c + 1, Image: subImage(img, image.Rect(cols[c], rows[r], cols[c+1], rows[r+1]))})
		}
	}
	return tiles
}

// GridCuts returns the evenly spaced cut lines for n equal parts.
func GridCuts(n int) []float64 {
	var cuts []float64
	for i := 1; i < n; i++ {
		cuts = append(cuts, float64(i)/float64(n))
	}
	return cuts
}

// ResizeLongEdge scales the image so its long edge equals edge pixels.
func ResizeLongEdge(img *image.NRGBA, edge int) (*image.NRGBA, error) {
	if edge < 1 || edge > MaxResizeEdge {
		return nil, fail("invalid_size", "Use a --long-edge between 1 and %d pixels.", MaxResizeEdge)
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w >= h {
		return Resize(img, edge, max(1, int(math.Round(float64(h)*float64(edge)/float64(w))))), nil
	}
	return Resize(img, max(1, int(math.Round(float64(w)*float64(edge)/float64(h)))), edge), nil
}

type tap struct {
	index  int
	weight float32
}

func catmullRom(x float64) float64 {
	x = math.Abs(x)
	switch {
	case x < 1:
		return 1.5*x*x*x - 2.5*x*x + 1
	case x < 2:
		return -0.5*x*x*x + 2.5*x*x - 4*x + 2
	}
	return 0
}

func resampleTaps(src, dst int) [][]tap {
	scale := float64(src) / float64(dst)
	filter := math.Max(scale, 1)
	support := 2 * filter
	out := make([][]tap, dst)
	for i := range out {
		center := (float64(i)+0.5)*scale - 0.5
		var taps []tap
		var sum float64
		for j := int(math.Ceil(center - support)); j <= int(math.Floor(center+support)); j++ {
			w := catmullRom((float64(j) - center) / filter)
			if w == 0 {
				continue
			}
			taps = append(taps, tap{clampInt(j, 0, src-1), float32(w)})
			sum += w
		}
		for k := range taps {
			taps[k].weight /= float32(sum)
		}
		out[i] = taps
	}
	return out
}

// Resize resamples with a Catmull-Rom (bicubic) filter in premultiplied alpha,
// widened when shrinking so that downscaling does not alias.
func Resize(img *image.NRGBA, w, h int) *image.NRGBA {
	sw, sh := img.Rect.Dx(), img.Rect.Dy()
	if sw == w && sh == h {
		return subImage(img, img.Rect)
	}
	xt, yt := resampleTaps(sw, w), resampleTaps(sh, h)
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	// The separable filter needs all source rows, but each output column is
	// independent. Reuse one narrow strip of horizontal results.
	stride := min(w, 64)
	mid := make([][4]float32, stride*sh)
	for start := 0; start < w; start += stride {
		columns := min(stride, w-start)
		for y := 0; y < sh; y++ {
			row := img.Pix[img.PixOffset(0, y):]
			for x := 0; x < columns; x++ {
				var acc [4]float32
				for _, t := range xt[start+x] {
					p := t.index * 4
					a := float32(row[p+3]) / 255
					for c := 0; c < 3; c++ {
						premultiplied := float32(row[p+c]) * a
						acc[c] += premultiplied * t.weight
					}
					acc[3] += (a * 255) * t.weight
				}
				mid[y*stride+x] = acc
			}
		}
		for y := 0; y < h; y++ {
			for x := 0; x < columns; x++ {
				var acc [4]float32
				for _, t := range yt[y] {
					p := mid[t.index*stride+x]
					for c := 0; c < 4; c++ {
						acc[c] += p[c] * t.weight
					}
				}
				o := out.PixOffset(start+x, y)
				a := clampF(acc[3], 0, 255)
				out.Pix[o+3] = uint8(a + 0.5)
				if a > 0 {
					for c := 0; c < 3; c++ {
						out.Pix[o+c] = uint8(clampF(acc[c]*255/a, 0, 255) + 0.5)
					}
				}
			}
		}
	}
	return out
}

func clampF(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// editRegion reproduces the web's maskEditRegion: the region is opaque where
// the mask is transparent (the painted area of an edit mask), softened by a
// blur of 0.4% of the long edge.
func editRegion(mask *image.NRGBA, w, h int, invert bool) []float32 {
	if mask.Rect.Dx() != w || mask.Rect.Dy() != h {
		mask = Resize(mask, w, h)
	}
	region := make([]float32, w*h)
	for i := range region {
		a := float32(mask.Pix[i*4+3]) / 255
		if invert {
			region[i] = a
		} else {
			region[i] = 1 - a
		}
	}
	feather := max(1, int(math.Round(float64(max(w, h))*0.004)))
	return blur(region, w, h, feather)
}

// blur approximates a Gaussian with three box passes in each direction.
func blur(values []float32, w, h, radius int) []float32 {
	tmp := make([]float32, len(values))
	for pass := 0; pass < 3; pass++ {
		boxPass(values, tmp, w, h, radius, true)
		boxPass(tmp, values, w, h, radius, false)
	}
	return values
}

func boxPass(src, dst []float32, w, h, r int, horizontal bool) {
	n, lines := w, h
	if !horizontal {
		n, lines = h, w
	}
	at := func(line, i int) int {
		if horizontal {
			return line*w + i
		}
		return i*w + line
	}
	for line := 0; line < lines; line++ {
		var sum float32
		for i := -r; i <= r; i++ {
			sum += src[at(line, clampInt(i, 0, n-1))]
		}
		for i := 0; i < n; i++ {
			dst[at(line, i)] = sum / float32(2*r+1)
			sum += src[at(line, clampInt(i+r+1, 0, n-1))] - src[at(line, clampInt(i-r, 0, n-1))]
		}
	}
}

// Cutout keeps the source only inside the mask region (canvas destination-in).
// As on the web, the region is where the mask is transparent; invert keeps the
// opaque part of the mask instead.
func Cutout(img, mask *image.NRGBA, invert bool) *image.NRGBA {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	region := editRegion(mask, w, h, invert)
	out := subImage(img, img.Rect)
	for i, a := range region {
		out.Pix[i*4+3] = uint8(float32(out.Pix[i*4+3])*clampF(a, 0, 1) + 0.5)
	}
	return out
}

// MergeMaskedEdit pastes the edited image (resized to the original) over the
// original only inside the mask region, matching composeMaskedEdit on the web.
func MergeMaskedEdit(original, edited, mask *image.NRGBA) *image.NRGBA {
	w, h := original.Rect.Dx(), original.Rect.Dy()
	if edited.Rect.Dx() != w || edited.Rect.Dy() != h {
		edited = Resize(edited, w, h)
	}
	region := editRegion(mask, w, h, false)
	out := subImage(original, original.Rect)
	for i, a := range region {
		p := i * 4
		over(out.Pix[p:p+4], edited.Pix[p:p+4], clampF(a, 0, 1))
	}
	return out
}

// over composites one NRGBA source pixel onto dst with an extra opacity factor.
func over(dst, src []uint8, opacity float32) {
	sa := float32(src[3]) / 255 * opacity
	if sa <= 0 {
		return
	}
	da := float32(dst[3]) / 255
	oa := sa + da*(1-sa)
	for c := 0; c < 3; c++ {
		v := (float32(src[c])*sa + float32(dst[c])*da*(1-sa)) / oa
		dst[c] = uint8(clampF(v, 0, 255) + 0.5)
	}
	dst[3] = uint8(clampF(oa*255, 0, 255) + 0.5)
}

// Pad places img on a transparent width×height canvas with its top-left at
// (x, y), the input an outpaint edit expects. Parts outside the canvas are cut.
func Pad(img *image.NRGBA, width, height, x, y int) (*image.NRGBA, error) {
	if !validImageSize(width, height) {
		return nil, fail("invalid_size", "Use a canvas within %d pixels per edge and %d total pixels.", MaxImageEdge, maxImagePixels)
	}
	r := image.Rect(x, y, x+img.Rect.Dx(), y+img.Rect.Dy())
	if !r.Overlaps(image.Rect(0, 0, width, height)) {
		return nil, fail("invalid_offset", "The source would be outside the padded canvas. Check --x and --y.")
	}
	out := image.NewNRGBA(image.Rect(0, 0, width, height))
	draw.Draw(out, r, img, image.Point{}, draw.Src)
	return out, nil
}

// Fill returns a width×height image of one color.
func Fill(width, height int, c color.NRGBA) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i := 0; i < width*height; i++ {
		out.Pix[i*4], out.Pix[i*4+1], out.Pix[i*4+2], out.Pix[i*4+3] = c.R, c.G, c.B, c.A
	}
	return out
}
