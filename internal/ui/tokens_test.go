package ui

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The interface may use only the design tokens in assets/tokens.css. This
// test fails on raw colours or sizes in the web app's stylesheets and
// components. Media query conditions are exempt: custom properties cannot be
// used there.
func TestStylesUseOnlyTokens(t *testing.T) {
	rawColour := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|\b(rgb|rgba|hsl|hsla|oklch|lab)\(`)
	rawSize := regexp.MustCompile(`\b\d*\.?\d+(px|rem|em|pt|vh|vw)\b`)
	src := os.DirFS("../../web/src")

	checked := 0
	err := fs.WalkDir(src, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		css := strings.HasSuffix(path, ".css")
		tsx := strings.HasSuffix(path, ".tsx")
		if !css && !tsx {
			return nil
		}
		b, err := fs.ReadFile(src, path)
		if err != nil {
			return err
		}
		checked++
		for i, line := range strings.Split(string(b), "\n") {
			trim := strings.TrimSpace(line)
			if strings.HasPrefix(trim, "/*") || strings.HasPrefix(trim, "//") || strings.HasPrefix(trim, "*") || strings.HasPrefix(trim, "@media") {
				continue
			}
			if rawColour.MatchString(line) || (css && rawSize.MatchString(line)) {
				t.Errorf("web/src/%s:%d uses a raw value instead of a token: %s", path, i+1, trim)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("found no stylesheets or components under web/src")
	}
}
