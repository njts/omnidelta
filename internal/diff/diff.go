// Package diff finds what was added to a page between two reads of it.
//
// Pages are compared line by line, as multisets: a line counts as added when
// the new text has it more often than the old one. Lines that only moved,
// or changed in spacing, are not changes. That suits changelogs and
// deprecation pages, where news arrives as new lines and reordering is noise.
package diff

import (
	"strings"
)

// Line is one line of the new text.
type Line struct {
	Text  string
	Added bool
}

// Hunk is a run of added lines with up to Context lines around it.
type Hunk struct {
	Start int // index of the hunk's first line in the new text
	Lines []Line
}

// Context is how many unchanged lines surround each run of added lines.
const Context = 2

func normalize(s string) string { return strings.Join(strings.Fields(s), " ") }

// Added returns the hunks of lines in next that prev does not have. Blank
// lines are never changes.
func Added(prev, next string) []Hunk {
	have := map[string]int{}
	for _, l := range strings.Split(prev, "\n") {
		if n := normalize(l); n != "" {
			have[n]++
		}
	}
	lines := strings.Split(next, "\n")
	added := make([]bool, len(lines))
	any := false
	for i, l := range lines {
		n := normalize(l)
		if n == "" {
			continue
		}
		if have[n] > 0 {
			have[n]--
			continue
		}
		added[i] = true
		any = true
	}
	if !any {
		return nil
	}

	// Group added lines whose context would touch, then pad each group.
	var hunks []Hunk
	for i := 0; i < len(lines); i++ {
		if !added[i] {
			continue
		}
		end := i
		for j := i + 1; j < len(lines) && j <= end+2*Context+1; j++ {
			if added[j] {
				end = j
			}
		}
		from, to := max(0, i-Context), min(len(lines)-1, end+Context)
		h := Hunk{Start: from}
		for k := from; k <= to; k++ {
			h.Lines = append(h.Lines, Line{Text: lines[k], Added: added[k]})
		}
		hunks = append(hunks, h)
		i = end
	}
	return hunks
}

// Text joins hunks into plain text for reading: the lines as they appear on
// the page, with hunks separated by a line holding only "…". No markers are
// added, so quotes taken from it appear in the page as written.
func Text(hunks []Hunk) string {
	var b strings.Builder
	for i, h := range hunks {
		if i > 0 {
			b.WriteString("…\n")
		}
		for _, l := range h.Lines {
			b.WriteString(l.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// AddedCount is the number of added lines in hunks.
func AddedCount(hunks []Hunk) int {
	n := 0
	for _, h := range hunks {
		for _, l := range h.Lines {
			if l.Added {
				n++
			}
		}
	}
	return n
}
