package mediatool

import (
	"context"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

func gradient(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x * 255 / max(1, w-1)), uint8(y * 255 / max(1, h-1)), 80, 255})
		}
	}
	return img
}

func TestCropRotateFlipSplit(t *testing.T) {
	img := gradient(100, 50)
	img.SetNRGBA(0, 0, color.NRGBA{1, 2, 3, 255})
	for _, tc := range []struct {
		name  string
		rect  string
		w, h  int
		valid bool
	}{
		{"half", "0,0,0.5,1", 50, 50, true},
		{"center", "0.25,0.25,0.5,0.5", 50, 25, true},
		{"outside", "0.6,0,0.5,1", 0, 0, false},
		{"zero", "0,0,0,1", 0, 0, false},
		{"garbage", "a,b", 0, 0, false},
	} {
		r, err := ParseRect(tc.rect)
		if (err == nil) != tc.valid {
			t.Fatalf("%s: rect validity %v", tc.name, err)
		}
		if !tc.valid {
			continue
		}
		if got := Crop(img, r); got.Rect.Dx() != tc.w || got.Rect.Dy() != tc.h {
			t.Fatalf("%s: crop size %v", tc.name, got.Rect)
		}
	}
	for _, tc := range []struct {
		deg        int
		w, h       int
		x, y       int // where the marked (0,0) pixel lands
		shouldFail bool
	}{
		{90, 50, 100, 49, 0, false},
		{-90, 50, 100, 0, 99, false},
		{270, 50, 100, 0, 99, false},
		{180, 100, 50, 99, 49, false},
		{45, 0, 0, 0, 0, true},
	} {
		got, err := Rotate(img, tc.deg)
		if (err != nil) != tc.shouldFail {
			t.Fatalf("rotate %d: %v", tc.deg, err)
		}
		if err != nil {
			continue
		}
		if got.Rect.Dx() != tc.w || got.Rect.Dy() != tc.h || got.NRGBAAt(tc.x, tc.y) != (color.NRGBA{1, 2, 3, 255}) {
			t.Fatalf("rotate %d: size %v marker %v", tc.deg, got.Rect, got.NRGBAAt(tc.x, tc.y))
		}
	}
	h, _ := Flip(img, "h")
	v, _ := Flip(img, "v")
	if h.NRGBAAt(99, 0) != (color.NRGBA{1, 2, 3, 255}) || v.NRGBAAt(0, 49) != (color.NRGBA{1, 2, 3, 255}) {
		t.Fatal("flip moved the marker to the wrong corner")
	}
	if _, err := Flip(img, "x"); err == nil {
		t.Fatal("invalid axis accepted")
	}
	tiles := Split(img, GridCuts(3), GridCuts(2))
	if len(tiles) != 6 || tiles[0].Image.Rect.Dx() != 33 || tiles[5].Row != 2 || tiles[5].Col != 3 || tiles[5].Image.Rect.Dx() != 33 {
		t.Fatalf("grid split: %d tiles", len(tiles))
	}
	cuts, err := ParseCuts("0.2,0.7")
	if err != nil {
		t.Fatal(err)
	}
	custom := Split(img, cuts, nil)
	if len(custom) != 3 || custom[0].Image.Rect.Dx() != 20 || custom[1].Image.Rect.Dx() != 50 || custom[2].Image.Rect.Dx() != 30 {
		t.Fatal("custom cut lines were not respected")
	}
	if _, err := ParseCuts("0.7,0.2"); err == nil {
		t.Fatal("decreasing cuts accepted")
	}
}

func TestResizeKeepsAspectAndColor(t *testing.T) {
	solid := Fill(300, 100, color.NRGBA{200, 10, 10, 255})
	for _, tc := range []struct {
		edge, w, h int
		ok         bool
	}{
		{600, 600, 200, true},
		{150, 150, 50, true},
		{4096, 4096, 1365, true},
		{4097, 0, 0, false},
		{0, 0, 0, false},
	} {
		got, err := ResizeLongEdge(solid, tc.edge)
		if (err == nil) != tc.ok {
			t.Fatalf("edge %d: %v", tc.edge, err)
		}
		if err != nil {
			continue
		}
		if got.Rect.Dx() != tc.w || got.Rect.Dy() != tc.h {
			t.Fatalf("edge %d: got %v", tc.edge, got.Rect)
		}
		if c := got.NRGBAAt(tc.w/2, tc.h/2); c.R < 195 || c.G > 15 || c.A != 255 {
			t.Fatalf("edge %d: color drifted to %v", tc.edge, c)
		}
	}
}

func TestResizeKeepsScratchProportionalToStripWidth(t *testing.T) {
	img := gradient(1024, 900)
	measurement := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			Resize(img, 64, 56)
		}
	})
	if allocated := measurement.AllocedBytesPerOp(); allocated > 4<<20 {
		t.Fatalf("resizing allocated %d bytes per image, want at most 4 MiB", allocated)
	}
}

func TestComposeRejectsOverflowingLayerSize(t *testing.T) {
	dir := t.TempDir()
	if err := SavePNG(filepath.Join(dir, "layer.png"), gradient(2, 2)); err != nil {
		t.Fatal(err)
	}
	_, err := Compose(context.Background(), ComposeSpec{Width: 2, Height: 2, Layers: []Layer{{
		Shape: Shape{Type: "image"}, Path: "layer.png", Scale: 1e308,
	}}}, dir)
	if problem, ok := IsMediaError(err); !ok || problem.Code != "invalid_spec" {
		t.Fatalf("expected invalid_spec for overflowing layer size, got %v", err)
	}
}

func TestMaskToolsFollowWebConvention(t *testing.T) {
	img := Fill(100, 100, color.NRGBA{0, 0, 255, 255})
	mask := Fill(100, 100, color.NRGBA{0, 0, 0, 255})
	for y := 0; y < 100; y++ {
		for x := 0; x < 50; x++ {
			mask.SetNRGBA(x, y, color.NRGBA{}) // transparent = selected region
		}
	}
	cut := Cutout(img, mask, false)
	if cut.NRGBAAt(10, 50).A != 255 || cut.NRGBAAt(90, 50).A != 0 {
		t.Fatalf("cutout alpha left=%d right=%d", cut.NRGBAAt(10, 50).A, cut.NRGBAAt(90, 50).A)
	}
	inv := Cutout(img, mask, true)
	if inv.NRGBAAt(10, 50).A != 0 || inv.NRGBAAt(90, 50).A != 255 {
		t.Fatal("inverted cutout kept the wrong side")
	}
	edited := Fill(50, 50, color.NRGBA{255, 0, 0, 255}) // resized to the original
	merged := MergeMaskedEdit(img, edited, mask)
	if c := merged.NRGBAAt(10, 50); c.R != 255 || c.B != 0 {
		t.Fatalf("edit not pasted inside the mask: %v", c)
	}
	if c := merged.NRGBAAt(90, 50); c.B != 255 || c.R != 0 {
		t.Fatalf("original not kept outside the mask: %v", c)
	}
	padded, err := Pad(Fill(10, 10, color.NRGBA{9, 9, 9, 255}), 40, 30, 15, 10)
	if err != nil || padded.Rect.Dx() != 40 || padded.NRGBAAt(0, 0).A != 0 || padded.NRGBAAt(15, 10).A != 255 || padded.NRGBAAt(25, 20).A != 0 {
		t.Fatalf("pad: %v", err)
	}
	if _, err := Pad(img, 10, 10, 50, 50); err == nil {
		t.Fatal("pad accepted a source outside the canvas")
	}
}

func TestAnnotateAndCompose(t *testing.T) {
	base := Fill(200, 100, color.NRGBA{255, 255, 255, 255})
	opacity := 0.5
	out, err := Annotate(base, AnnotateSpec{Shapes: []Shape{
		{Type: "rect", X: 10, Y: 10, W: 50, H: 40, Color: "#00ff00", Width: 4},
		{Type: "arrow", X1: 100, Y1: 50, X2: 190, Y2: 50, Color: "#0000ff", Width: 4},
		{Type: "ellipse", X: 60, Y: 60, W: 30, H: 30, Fill: "#ff0000", Opacity: &opacity},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if c := out.NRGBAAt(10, 30); c.G != 255 || c.R != 0 {
		t.Fatalf("rect stroke missing: %v", c)
	}
	if c := out.NRGBAAt(35, 30); c != (color.NRGBA{255, 255, 255, 255}) {
		t.Fatalf("rect interior painted: %v", c)
	}
	if c := out.NRGBAAt(185, 50); c.B != 255 || c.R > 10 {
		t.Fatalf("arrow head missing: %v", c)
	}
	if c := out.NRGBAAt(75, 75); c.R != 255 || c.G < 120 || c.G > 135 {
		t.Fatalf("half-opaque ellipse fill wrong: %v", c)
	}
	ratio, err := Annotate(base, AnnotateSpec{Units: "ratio", Shapes: []Shape{{Type: "line", X1: 0, Y1: 0.5, X2: 1, Y2: 0.5, Width: 2}}})
	if err != nil || ratio.NRGBAAt(100, 50).R != 255 || ratio.NRGBAAt(100, 50).G > 100 {
		t.Fatalf("ratio line: %v", err)
	}
	if _, err := Annotate(base, AnnotateSpec{Shapes: []Shape{{Type: "text", Text: "hi"}}}); err == nil || err.(*Error).Code != "text_unsupported" {
		t.Fatalf("text should be rejected clearly: %v", err)
	}

	dir := t.TempDir()
	layer := filepath.Join(dir, "layer.png")
	if err := SavePNG(layer, Fill(10, 10, color.NRGBA{0, 0, 0, 255})); err != nil {
		t.Fatal(err)
	}
	if err := SavePNG(layer, base); err == nil {
		t.Fatal("SavePNG overwrote an existing file")
	}
	half := 0.5
	composed, err := Compose(context.Background(), ComposeSpec{Width: 50, Height: 50, Background: "#ffffff", Layers: []Layer{
		{Shape: Shape{Type: "image", X: 5, Y: 5}, Path: "layer.png", Scale: 2},
		{Shape: Shape{Type: "image", X: 30, Y: 30, W: 10}, Path: layer, Opacity: &half},
		{Shape: Shape{Type: "rect", X: 0, Y: 0, W: 50, H: 50, Width: 2, Color: "#ff0000"}},
	}}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if c := composed.NRGBAAt(20, 20); c != (color.NRGBA{0, 0, 0, 255}) {
		t.Fatalf("scaled image layer missing: %v", c)
	}
	if c := composed.NRGBAAt(35, 35); c.R < 120 || c.R > 135 {
		t.Fatalf("half-opaque layer wrong: %v", c)
	}
	if c := composed.NRGBAAt(0, 25); c.R != 255 || c.G != 0 {
		t.Fatalf("shape layer missing: %v", c)
	}
	loaded, err := LoadImage(context.Background(), layer)
	if err != nil || loaded.Rect.Dx() != 10 {
		t.Fatalf("load: %v", err)
	}
	bad := filepath.Join(dir, "bad.png")
	os.WriteFile(bad, []byte("nope"), 0o644)
	if _, err := LoadImage(context.Background(), bad); err == nil {
		t.Fatal("garbage decoded")
	}
}
