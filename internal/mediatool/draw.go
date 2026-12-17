package mediatool

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Shape is one overlay drawn by annotate and compose. Coordinates are pixels
// unless the enclosing spec sets "units":"ratio" (0 to 1 of the canvas).
type Shape struct {
	Type    string   `json:"type"` // rect, ellipse, line, arrow, text (text is rejected)
	X       float64  `json:"x"`
	Y       float64  `json:"y"`
	W       float64  `json:"w"`
	H       float64  `json:"h"`
	X1      float64  `json:"x1"`
	Y1      float64  `json:"y1"`
	X2      float64  `json:"x2"`
	Y2      float64  `json:"y2"`
	Color   string   `json:"color"`
	Fill    string   `json:"fill"`
	Width   float64  `json:"width"`
	Opacity *float64 `json:"opacity"`
	Text    string   `json:"text"`
}

// AnnotateSpec lists shapes to draw on top of one image.
type AnnotateSpec struct {
	Units  string  `json:"units"`
	Shapes []Shape `json:"shapes"`
}

// Layer is a compose layer: an image or a shape.
type Layer struct {
	Shape
	Path    string   `json:"path"`
	Scale   float64  `json:"scale"`
	Opacity *float64 `json:"opacity"`
}

// ComposeSpec describes a flat layer document rendered to one PNG.
type ComposeSpec struct {
	Width      int     `json:"width"`
	Height     int     `json:"height"`
	Background string  `json:"background"`
	Units      string  `json:"units"`
	Layers     []Layer `json:"layers"`
}

// ReadJSON decodes one strict JSON object of at most 1 MiB.
func ReadJSON(path string, into any) error {
	f, err := os.Open(path)
	if err != nil {
		return fail("spec_unreadable", "Cannot open the spec %s.", filepath.Base(path))
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil || len(data) > 1<<20 {
		return fail("invalid_spec", "Use a JSON spec within 1 MiB.")
	}
	d := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil || d.Decode(new(json.RawMessage)) != io.EOF {
		return fail("invalid_spec", "The spec is not one JSON object with the documented fields: %v", err)
	}
	return nil
}

// ParseColor reads #rgb, #rrggbb or #rrggbbaa, or "transparent".
func ParseColor(value string, fallback color.NRGBA) (color.NRGBA, error) {
	if value == "" {
		return fallback, nil
	}
	if value == "transparent" {
		return color.NRGBA{}, nil
	}
	hex := strings.TrimPrefix(value, "#")
	if len(hex) == 3 {
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	}
	if len(hex) == 6 {
		hex += "ff"
	}
	n, err := strconv.ParseUint(hex, 16, 32)
	if len(hex) != 8 || err != nil || !strings.HasPrefix(value, "#") {
		return color.NRGBA{}, fail("invalid_color", "Use colors like #ff3b30, #ff3b3080 or transparent, not %q.", value)
	}
	return color.NRGBA{uint8(n >> 24), uint8(n >> 16), uint8(n >> 8), uint8(n)}, nil
}

var defaultStroke = color.NRGBA{255, 59, 48, 255}

// Annotate draws the spec's shapes onto a copy of img.
func Annotate(img *image.NRGBA, spec AnnotateSpec) (*image.NRGBA, error) {
	if len(spec.Shapes) == 0 || len(spec.Shapes) > 500 {
		return nil, fail("invalid_spec", "Annotate needs 1 to 500 shapes.")
	}
	out := subImage(img, img.Rect)
	for i, shape := range spec.Shapes {
		if err := drawShape(out, shape, spec.Units, 1); err != nil {
			return nil, withIndex(err, "shapes", i)
		}
	}
	return out, nil
}

func withIndex(err error, field string, i int) error {
	if e, ok := err.(*Error); ok {
		return &Error{Code: e.Code, Message: field + "[" + strconv.Itoa(i) + "]: " + e.Message}
	}
	return err
}

func scaleUnits(shape Shape, units string, w, h int) (Shape, error) {
	switch units {
	case "", "px":
		return shape, nil
	case "ratio":
		fw, fh := float64(w), float64(h)
		shape.X, shape.W, shape.X1, shape.X2 = shape.X*fw, shape.W*fw, shape.X1*fw, shape.X2*fw
		shape.Y, shape.H, shape.Y1, shape.Y2 = shape.Y*fh, shape.H*fh, shape.Y1*fh, shape.Y2*fh
		return shape, nil
	}
	return shape, fail("invalid_spec", "units must be px or ratio.")
}

func drawShape(dst *image.NRGBA, shape Shape, units string, layerOpacity float64) error {
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	shape, err := scaleUnits(shape, units, w, h)
	if err != nil {
		return err
	}
	stroke, err := ParseColor(shape.Color, defaultStroke)
	if err != nil {
		return err
	}
	fill, err := ParseColor(shape.Fill, color.NRGBA{})
	if err != nil {
		return err
	}
	opacity := layerOpacity
	if shape.Opacity != nil {
		if *shape.Opacity < 0 || *shape.Opacity > 1 {
			return fail("invalid_spec", "opacity must be between 0 and 1.")
		}
		opacity *= *shape.Opacity
	}
	lw := shape.Width
	if lw == 0 {
		lw = math.Max(2, math.Round(float64(max(w, h))*0.004))
	}
	if lw < 0 || lw > 1000 {
		return fail("invalid_spec", "width must be between 0 and 1000 pixels.")
	}
	half := lw / 2
	switch shape.Type {
	case "rect":
		if shape.W <= 0 || shape.H <= 0 {
			return fail("invalid_spec", "A rect needs positive w and h.")
		}
		x0, y0, x1, y1 := shape.X, shape.Y, shape.X+shape.W, shape.Y+shape.H
		inside := func(px, py float64) bool { return px >= x0 && px <= x1 && py >= y0 && py <= y1 }
		if fill.A > 0 {
			paint(dst, x0, y0, x1, y1, fill, opacity, inside)
		}
		paint(dst, x0-half, y0-half, x1+half, y1+half, stroke, opacity, func(px, py float64) bool {
			outer := px >= x0-half && px <= x1+half && py >= y0-half && py <= y1+half
			inner := px > x0+half && px < x1-half && py > y0+half && py < y1-half
			return outer && !inner
		})
	case "ellipse":
		if shape.W <= 0 || shape.H <= 0 {
			return fail("invalid_spec", "An ellipse needs positive w and h.")
		}
		cx, cy, rx, ry := shape.X+shape.W/2, shape.Y+shape.H/2, shape.W/2, shape.H/2
		in := func(px, py, ax, ay float64) bool {
			if ax <= 0 || ay <= 0 {
				return false
			}
			dx, dy := (px-cx)/ax, (py-cy)/ay
			return dx*dx+dy*dy <= 1
		}
		if fill.A > 0 {
			paint(dst, cx-rx, cy-ry, cx+rx, cy+ry, fill, opacity, func(px, py float64) bool { return in(px, py, rx, ry) })
		}
		paint(dst, cx-rx-half, cy-ry-half, cx+rx+half, cy+ry+half, stroke, opacity, func(px, py float64) bool {
			return in(px, py, rx+half, ry+half) && !in(px, py, rx-half, ry-half)
		})
	case "line", "arrow":
		x1, y1, x2, y2 := shape.X1, shape.Y1, shape.X2, shape.Y2
		length := math.Hypot(x2-x1, y2-y1)
		if length < 1 {
			return fail("invalid_spec", "A line or arrow needs two distinct points x1,y1 and x2,y2.")
		}
		ex, ey := x2, y2
		var head [3][2]float64
		if shape.Type == "arrow" {
			headLen := math.Min(length*0.6, math.Max(lw*4, 12))
			ux, uy := (x2-x1)/length, (y2-y1)/length
			bx, by := x2-ux*headLen, y2-uy*headLen
			wing := headLen * 0.5
			head = [3][2]float64{{x2, y2}, {bx - uy*wing, by + ux*wing}, {bx + uy*wing, by - ux*wing}}
			ex, ey = bx+ux*half, by+uy*half
		}
		minX, maxX := math.Min(x1, x2)-lw*4-12, math.Max(x1, x2)+lw*4+12
		minY, maxY := math.Min(y1, y2)-lw*4-12, math.Max(y1, y2)+lw*4+12
		paint(dst, minX, minY, maxX, maxY, stroke, opacity, func(px, py float64) bool {
			if segmentDistance(px, py, x1, y1, ex, ey) <= half {
				return true
			}
			return shape.Type == "arrow" && inTriangle(px, py, head)
		})
	case "text":
		return fail("text_unsupported", "Text overlays are not supported: the CLI has no font renderer without third-party packages. Draw shapes here and put words in a text card.")
	default:
		return fail("invalid_spec", "Shape type must be rect, ellipse, line or arrow.")
	}
	return nil
}

func segmentDistance(px, py, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	t := ((px-x1)*dx + (py-y1)*dy) / (dx*dx + dy*dy)
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(px-(x1+t*dx), py-(y1+t*dy))
}

func inTriangle(px, py float64, tri [3][2]float64) bool {
	sign := func(a, b [2]float64) float64 { return (px-b[0])*(a[1]-b[1]) - (a[0]-b[0])*(py-b[1]) }
	d1, d2, d3 := sign(tri[0], tri[1]), sign(tri[1], tri[2]), sign(tri[2], tri[0])
	neg := d1 < 0 || d2 < 0 || d3 < 0
	pos := d1 > 0 || d2 > 0 || d3 > 0
	return !(neg && pos)
}

// paint blends c into dst over the bounding box with 4×4 supersampled coverage.
func paint(dst *image.NRGBA, x0, y0, x1, y1 float64, c color.NRGBA, opacity float64, inside func(x, y float64) bool) {
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	ix0, iy0 := clampInt(int(math.Floor(x0)), 0, w), clampInt(int(math.Floor(y0)), 0, h)
	ix1, iy1 := clampInt(int(math.Ceil(x1)), 0, w), clampInt(int(math.Ceil(y1)), 0, h)
	src := []uint8{c.R, c.G, c.B, c.A}
	for y := iy0; y < iy1; y++ {
		for x := ix0; x < ix1; x++ {
			hits := 0
			for sy := 0; sy < 4; sy++ {
				for sx := 0; sx < 4; sx++ {
					if inside(float64(x)+(float64(sx)+0.5)/4, float64(y)+(float64(sy)+0.5)/4) {
						hits++
					}
				}
			}
			if hits > 0 {
				o := dst.PixOffset(x, y)
				over(dst.Pix[o:o+4], src, float32(opacity)*float32(hits)/16)
			}
		}
	}
}

// Compose renders image and shape layers in order. Relative image paths are
// resolved from baseDir.
func Compose(ctx context.Context, spec ComposeSpec, baseDir string) (*image.NRGBA, error) {
	if len(spec.Layers) == 0 || len(spec.Layers) > 200 {
		return nil, fail("invalid_spec", "Compose needs 1 to 200 layers.")
	}
	loadLayer := func(i int, layer Layer) (*image.NRGBA, error) {
		path := layer.Path
		if path == "" {
			return nil, withIndex(fail("invalid_spec", "An image layer needs a path."), "layers", i)
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(baseDir, path)
		}
		img, err := LoadImage(ctx, path)
		if err != nil {
			return nil, withIndex(err, "layers", i)
		}
		return img, nil
	}
	var firstImage *image.NRGBA
	firstIndex := -1
	if spec.Width == 0 && spec.Height == 0 {
		for i, layer := range spec.Layers {
			if layer.Type == "image" {
				img, err := loadLayer(i, layer)
				if err != nil {
					return nil, err
				}
				firstIndex, firstImage = i, img
				spec.Width, spec.Height = img.Rect.Dx(), img.Rect.Dy()
				break
			}
		}
	}
	if !validImageSize(spec.Width, spec.Height) {
		return nil, fail("invalid_spec", "Set canvas dimensions within %d pixels per edge and %d total pixels, or use an image layer to set the dimensions.", MaxImageEdge, maxImagePixels)
	}
	bg, err := ParseColor(spec.Background, color.NRGBA{})
	if err != nil {
		return nil, err
	}
	out := Fill(spec.Width, spec.Height, bg)
	for i, layer := range spec.Layers {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		opacity := 1.0
		if layer.Opacity != nil {
			if *layer.Opacity < 0 || *layer.Opacity > 1 {
				return nil, withIndex(fail("invalid_spec", "opacity must be between 0 and 1."), "layers", i)
			}
			opacity = *layer.Opacity
		}
		if layer.Type != "image" {
			shape := layer.Shape
			shape.Opacity = nil
			if err := drawShape(out, shape, spec.Units, opacity); err != nil {
				return nil, withIndex(err, "layers", i)
			}
			continue
		}
		var img *image.NRGBA
		if i == firstIndex {
			img, firstImage = firstImage, nil
		} else {
			img, err = loadLayer(i, layer)
			if err != nil {
				return nil, err
			}
		}
		x, y := layer.X, layer.Y
		tw, th := layer.W, layer.H
		if spec.Units == "ratio" {
			x, y, tw, th = x*float64(spec.Width), y*float64(spec.Height), tw*float64(spec.Width), th*float64(spec.Height)
		} else if spec.Units != "" && spec.Units != "px" {
			return nil, fail("invalid_spec", "units must be px or ratio.")
		}
		sw, sh := float64(img.Rect.Dx()), float64(img.Rect.Dy())
		switch {
		case tw > 0 && th > 0:
		case tw > 0:
			th = sh * tw / sw
		case th > 0:
			tw = sw * th / sh
		default:
			scale := layer.Scale
			if scale == 0 {
				scale = 1
			}
			if scale < 0 {
				return nil, withIndex(fail("invalid_spec", "scale must be positive."), "layers", i)
			}
			tw, th = sw*scale, sh*scale
		}
		tw, th = math.Max(1, math.Round(tw)), math.Max(1, math.Round(th))
		if math.IsNaN(tw) || math.IsNaN(th) || tw > MaxImageEdge || th > MaxImageEdge || tw*th > maxImagePixels {
			return nil, withIndex(fail("invalid_spec", "A layer must fit within %d pixels per edge and %d total pixels.", MaxImageEdge, maxImagePixels), "layers", i)
		}
		rw, rh := int(tw), int(th)
		if rw != img.Rect.Dx() || rh != img.Rect.Dy() {
			img = Resize(img, rw, rh)
		}
		ox, oy := int(math.Round(x)), int(math.Round(y))
		for py := 0; py < rh; py++ {
			dy := oy + py
			if dy < 0 || dy >= spec.Height {
				continue
			}
			for px := 0; px < rw; px++ {
				dx := ox + px
				if dx < 0 || dx >= spec.Width {
					continue
				}
				o, s := out.PixOffset(dx, dy), img.PixOffset(px, py)
				over(out.Pix[o:o+4], img.Pix[s:s+4], float32(opacity))
			}
		}
	}
	return out, nil
}
