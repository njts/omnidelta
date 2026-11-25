package diff

import (
	"strings"
	"testing"
)

// show renders hunks as "+" for added lines and " " for context, with "@n"
// marking where each hunk starts.
func show(hunks []Hunk) string {
	var b strings.Builder
	for _, h := range hunks {
		b.WriteString("@")
		b.WriteString(itoa(h.Start))
		b.WriteByte('\n')
		for _, l := range h.Lines {
			if l.Added {
				b.WriteString("+")
			} else {
				b.WriteString(" ")
			}
			b.WriteString(l.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for ; n > 0; n /= 10 {
		d = append([]byte{byte('0' + n%10)}, d...)
	}
	return string(d)
}

func TestAdded(t *testing.T) {
	page := "# Deprecations\n\n## 2024-06-06\ngpt-4-32k shuts down 2025-06-06\n\n## 2023-11-06\ngpt-3.5-turbo-0613 shuts down 2024-09-13\n"
	tests := []struct {
		name, prev, next, want string
	}{
		{"identical", page, page, ""},
		{"first read: everything is added", "", "a\nb\n", "@0\n+a\n+b\n \n"},
		{
			"a new section at the top",
			page,
			strings.Replace(page, "## 2024-06-06", "## 2025-01-10\nembedding-v1 shuts down 2025-07-10\n\n## 2024-06-06", 1),
			"@0\n # Deprecations\n \n+## 2025-01-10\n+embedding-v1 shuts down 2025-07-10\n \n ## 2024-06-06\n",
		},
		{
			"spacing and blank lines are not changes",
			page,
			strings.ReplaceAll(page, " shuts", "   shuts") + "\n\n\n",
			"",
		},
		{
			"moved lines are not changes",
			"a\nb\nc\nd\n",
			"c\nd\na\nb\n",
			"",
		},
		{
			"a repeated line counts once more",
			"- Fixed bugs\n- Faster\n",
			"- Fixed bugs\n- Faster\n- Fixed bugs\n",
			"@0\n - Fixed bugs\n - Faster\n+- Fixed bugs\n \n",
		},
		{
			"far-apart additions are separate hunks",
			"1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n",
			"new top\n1\n2\n3\n4\n5\n6\n7\n8\n9\n10\nnew bottom\n",
			"@0\n+new top\n 1\n 2\n@9\n 9\n 10\n+new bottom\n \n",
		},
		{
			"near additions share one hunk",
			"1\n2\n3\n4\n",
			"1\nA\n2\nB\n3\n4\n",
			"@0\n 1\n+A\n 2\n+B\n 3\n 4\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := show(Added(tt.prev, tt.next)); got != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

func TestTextKeepsLinesAsWritten(t *testing.T) {
	hunks := Added("a\nb\n", "a\nb\nc: the  new line\n\nx\ny\nz\nw\nlast\n")
	got := Text(hunks)
	if !strings.Contains(got, "c: the  new line\n") {
		t.Errorf("text = %q; added lines must keep their spacing so quotes match the page", got)
	}
	if AddedCount(hunks) != 6 {
		t.Errorf("added = %d, want 6", AddedCount(hunks))
	}
	if Text(nil) != "" {
		t.Error("no hunks should give no text")
	}
}
