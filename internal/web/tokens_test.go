package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// The UI may use only the design tokens in assets/tokens.css. This test
// fails on raw colours or sizes anywhere else in the board's CSS, and on
// inline styles in templates.
func TestStylesUseOnlyTokens(t *testing.T) {
	rawColour := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|\b(rgb|rgba|hsl|hsla|oklch|lab)\(`)
	rawSize := regexp.MustCompile(`\b\d*\.?\d+(px|rem|em|pt|vh|vw)\b`)

	err := fs.WalkDir(files, "static", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".css") {
			return err
		}
		b, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "/*") {
				continue
			}
			if rawColour.MatchString(line) || rawSize.MatchString(line) {
				t.Errorf("%s:%d uses a raw value instead of a token: %s", path, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	err = fs.WalkDir(files, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "style=") || strings.Contains(string(b), "<style") {
			t.Errorf("%s has inline styles; put them in static/app.css using tokens", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
