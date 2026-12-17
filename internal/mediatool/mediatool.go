// Package mediatool reproduces the canvas web's browser-side media tools
// (image crop/rotate/split/resize/cutout, FFmpeg trims and frame grabs) with
// the Go standard library and the system FFmpeg.
package mediatool

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Ruicod/ifytv-cli/internal/fileops"
)

// Error carries a stable code for the CLI's JSON error object.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func fail(code, format string, args ...any) error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Rect is a rectangle in coordinates normalized to the source size (0 to 1).
type Rect struct{ X, Y, W, H float64 }

// ParseRect reads "x,y,w,h" with every value between 0 and 1.
func ParseRect(value string) (Rect, error) {
	parts, err := parseFloats(value)
	if err != nil || len(parts) != 4 {
		return Rect{}, fail("invalid_rect", "Use --rect x,y,w,h with values between 0 and 1.")
	}
	r := Rect{parts[0], parts[1], parts[2], parts[3]}
	if r.X < 0 || r.Y < 0 || r.W <= 0 || r.H <= 0 || r.X+r.W > 1.000001 || r.Y+r.H > 1.000001 {
		return Rect{}, fail("invalid_rect", "The rectangle must lie inside the source: x+w and y+h at most 1, width and height above 0.")
	}
	return r, nil
}

// ParseCuts reads a comma-separated list of increasing cut positions in (0, 1).
func ParseCuts(value string) ([]float64, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	cuts, err := parseFloats(value)
	if err != nil {
		return nil, fail("invalid_cuts", "Use comma-separated cut positions between 0 and 1.")
	}
	last := 0.0
	for _, cut := range cuts {
		if cut <= last || cut >= 1 {
			return nil, fail("invalid_cuts", "Cut positions must increase strictly between 0 and 1.")
		}
		last = cut
	}
	return cuts, nil
}

func parseFloats(value string) ([]float64, error) {
	var out []float64
	for _, part := range strings.Split(value, ",") {
		f, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil || f != f {
			return nil, errors.New("not a number")
		}
		out = append(out, f)
	}
	return out, nil
}

// ensureNew rejects an existing output so that a tool never overwrites files.
func ensureNew(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fail("output_exists", "The output %s already exists. Choose a new path.", filepath.Base(path))
	} else if !errors.Is(err, os.ErrNotExist) {
		return fail("invalid_output", "Cannot inspect the output path %s.", filepath.Base(path))
	}
	if info, err := os.Stat(filepath.Dir(path)); err != nil || !info.IsDir() {
		return fail("invalid_output", "The output directory for %s does not exist.", filepath.Base(path))
	}
	return nil
}

// tempBeside returns an unused temporary path next to path with the same extension.
func tempBeside(path string) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".ifytv-tool-*"+filepath.Ext(path))
	if err != nil {
		return "", fail("output_unwritable", "Cannot create a temporary file in the output directory.")
	}
	name := f.Name()
	f.Close()
	return name, nil
}

// publish moves a finished temporary file to its final name without replacing anything.
func publish(temp, path string) error {
	if err := fileops.Publish(temp, path, false); err != nil {
		os.Remove(temp)
		if errors.Is(err, os.ErrExist) {
			return fail("output_exists", "The output %s already exists. Choose a new path.", filepath.Base(path))
		}
		return fail("output_unwritable", "Cannot save %s.", filepath.Base(path))
	}
	os.Remove(temp)
	return nil
}

// PrepareDir creates an output directory for multi-file tools. An existing
// directory is accepted; the individual files must still be new.
func PrepareDir(dir string) error {
	if info, err := os.Stat(dir); err == nil {
		if !info.IsDir() {
			return fail("invalid_output", "The --out path for this tool must be a directory.")
		}
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fail("output_unwritable", "Cannot create the output directory.")
	}
	return nil
}
