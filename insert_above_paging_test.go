package tea

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestChunkOffset(t *testing.T) {
	tests := []struct {
		name  string
		lines []string
		w     int
		want  int
	}{
		{
			name:  "blank line counts as 1",
			lines: []string{""},
			w:     10,
			want:  1,
		},
		{
			name:  "exact-width line costs 1",
			lines: []string{"0123456789"}, // width 10, lw==w is NOT > w
			w:     10,
			want:  1,
		},
		{
			name:  "2w line costs 3",
			lines: []string{"01234567890123456789"}, // width 20 -> 1 + 20/10
			w:     10,
			want:  3,
		},
		{
			name:  "between w and 2w costs 2",
			lines: []string{"012345678901234"}, // width 15 -> 1 + 15/10
			w:     10,
			want:  2,
		},
		{
			name:  "mixed multi-line offset sums correctly",
			lines: []string{"", "0123456789", "01234567890123456789", "012345678901234"},
			// 1 + 1 + 3 + 2 = 7
			w:    10,
			want: 7,
		},
		{
			name:  "empty slice is zero",
			lines: []string{},
			w:     10,
			want:  0,
		},
		{
			name:  "zero width never adds wrap offset",
			lines: []string{"01234567890123456789"},
			w:     0,
			want:  1, // w>0 guard prevents division
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := chunkOffset(tt.lines, tt.w); got != tt.want {
				t.Errorf("chunkOffset(%q, %d) = %d, want %d", tt.lines, tt.w, got, tt.want)
			}
		})
	}
}

func concat(pages [][]string) []string {
	out := []string{}
	for _, p := range pages {
		out = append(out, p...)
	}
	return out
}

func TestPageByOffset(t *testing.T) {
	tests := []struct {
		name    string
		lines   []string
		w       int
		capRows int
	}{
		{
			name:    "empty input yields no pages",
			lines:   []string{},
			w:       10,
			capRows: 5,
		},
		{
			name:    "capRows large enough -> one chunk equal to whole input",
			lines:   []string{"", "0123456789", "012345678901234"},
			w:       10,
			capRows: 100,
		},
		{
			name:    "single 20-wide line with capRows 2 is its own chunk",
			lines:   []string{"01234567890123456789"}, // offset 3 > 2
			w:       10,
			capRows: 2,
		},
		{
			name:    "blanks survive and order preserved across multiple chunks",
			lines:   []string{"a", "", "b", "", "c", "", "d", ""},
			w:       10,
			capRows: 3,
		},
		{
			name:    "mix of wide and narrow lines splits correctly",
			lines:   []string{"0123456789", "01234567890123456789", "", "x", "012345678901234"},
			w:       10,
			capRows: 4,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pages := pageByOffset(tt.lines, tt.w, tt.capRows)

			// Empty input -> no pages.
			if len(tt.lines) == 0 {
				if len(pages) != 0 {
					t.Fatalf("expected no pages for empty input, got %d", len(pages))
				}
				return
			}

			// Every chunk must fit within capRows, UNLESS it is a single line
			// whose own offset already exceeds capRows.
			for i, p := range pages {
				off := chunkOffset(p, tt.w)
				if off > tt.capRows {
					if len(p) != 1 {
						t.Errorf("page %d offset %d > capRows %d but has %d lines (only an unsplittable single line may exceed)", i, off, tt.capRows, len(p))
					}
				}
				if len(p) == 0 {
					t.Errorf("page %d is empty", i)
				}
			}

			// Concatenating the chunks in order reproduces the input exactly.
			got := concat(pages)
			if !reflect.DeepEqual(got, tt.lines) {
				t.Errorf("concat(pages) = %q, want %q", got, tt.lines)
			}
		})
	}
}

// TestPageByOffsetNoClamp is the PRIMARY correctness proof for the stranding
// fix, independent of the renderer. The bug: insertAboveChunk emits
// CursorUp(chunkOffset+h-1). CursorUp CLAMPS at the top of the screen, so if
// chunkOffset+h-1 > termRows-1 (equivalently chunkOffset+h > termRows) the
// managed region gets stranded into scrollback.
//
// The fix pages the input with capRows = max(1, termRows-h) so that each chunk
// satisfies chunkOffset(chunk,w) <= capRows, hence chunkOffset+h <= termRows
// and the CursorUp can never clamp.
//
// This test verifies that invariant directly over a matrix of geometries and
// payloads. The ONLY permitted exception is an unsplittable single line whose
// own offset already exceeds capRows (documented in pageByOffset; this is the
// deferred "hard-wrap oversized line" residual, NOT part of this task).
func TestPageByOffsetNoClamp(t *testing.T) {
	geometries := []struct {
		w, h, termRows int
	}{
		{w: 20, h: 2, termRows: 6},
		{w: 20, h: 5, termRows: 6},
		{w: 80, h: 1, termRows: 24},
		{w: 80, h: 23, termRows: 24},
		{w: 10, h: 3, termRows: 10},
		{w: 1, h: 1, termRows: 2}, // extreme narrow
		{w: 40, h: 10, termRows: 50},
	}

	// Helper to build a payload of n lines of a given content.
	repeat := func(line string, n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = line
		}
		return out
	}

	for _, g := range geometries {
		// A line strictly wider than termRows*w cells, to exercise a line
		// whose own offset exceeds capRows (the unsplittable case).
		wideLine := strings.Repeat("X", (g.termRows+2)*max(g.w, 1))

		payloads := []struct {
			name  string
			lines []string
		}{
			{name: "short", lines: []string{"a", "b"}},
			{name: "tall", lines: repeat("line", 3*g.termRows)},
			{
				name: "mixed widths incl blanks and wide",
				lines: func() []string {
					var ls []string
					for i := 0; i < g.termRows; i++ {
						ls = append(ls, "", "narrow", strings.Repeat("y", g.w+g.w/2+1))
					}
					return ls
				}(),
			},
			{name: "single oversized line", lines: []string{wideLine}},
			{name: "oversized line among normal", lines: []string{"a", wideLine, "b"}},
		}

		capRows := g.termRows - g.h
		if capRows < 1 {
			capRows = 1
		}

		for _, p := range payloads {
			t.Run(fmt.Sprintf("w%d_h%d_rows%d/%s", g.w, g.h, g.termRows, p.name), func(t *testing.T) {
				if g.h >= g.termRows {
					t.Fatalf("test geometry invalid: h(%d) must be < termRows(%d)", g.h, g.termRows)
				}

				pages := pageByOffset(p.lines, g.w, capRows)

				for i, chunk := range pages {
					off := chunkOffset(chunk, g.w)
					noClamp := off+g.h <= g.termRows
					if !noClamp {
						// Permitted ONLY for an unsplittable single line whose
						// own offset already exceeds capRows.
						if !(len(chunk) == 1 && chunkOffset(chunk, g.w) > capRows) {
							t.Errorf("chunk %d offset %d + h %d = %d > termRows %d (would clamp); chunk=%q",
								i, off, g.h, off+g.h, g.termRows, chunk)
						}
					}
				}

				// No loss / no reorder.
				got := concat(pages)
				if !reflect.DeepEqual(got, p.lines) {
					// Normalize nil vs empty for the empty-payload edge.
					if !(len(got) == 0 && len(p.lines) == 0) {
						t.Errorf("concat(pages) != input\n got: %q\nwant: %q", got, p.lines)
					}
				}
			})
		}
	}
}

func TestPageByOffsetGreedyMaximal(t *testing.T) {
	// Verify greedy behavior: a chunk should grow until adding the next line
	// would exceed capRows.
	lines := []string{"a", "b", "c", "d"} // each offset 1
	pages := pageByOffset(lines, 10, 2)
	if len(pages) != 2 {
		t.Fatalf("expected 2 pages of 2 lines each, got %d pages: %v", len(pages), pages)
	}
	for i, p := range pages {
		if len(p) != 2 {
			t.Errorf("page %d expected 2 lines, got %d", i, len(p))
		}
	}
}
