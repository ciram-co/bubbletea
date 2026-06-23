package tea

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var cursorUpRe = regexp.MustCompile(`\x1b\[(\d+)A`)
var insertLineRe = regexp.MustCompile(`\x1b\[\d+L`)

// parseCursorUps returns the n value of every CursorUp (ESC[<n>A) sequence in
// out, in order of appearance.
func parseCursorUps(out string) []int {
	matches := cursorUpRe.FindAllStringSubmatch(out, -1)
	ns := make([]int, 0, len(matches))
	for _, m := range matches {
		n, _ := strconv.Atoi(m[1])
		ns = append(ns, n)
	}
	return ns
}

// setupSmallManagedRegion builds a cursedRenderer whose managed region height
// (s.cellbuf.Height()) is strictly less than the terminal row count
// (s.height). This is the REAL-world geometry: the managed region is just the
// bottom box, not the whole screen.
//
// We establish it by flushing a View with `h` content rows into a renderer
// constructed with `termRows` rows. flush() resizes s.cellbuf down to the
// frame's content height (see (*cursedRenderer).flush), leaving s.height at
// termRows. We then park the cursor at home so the offset math is deterministic
// and reset the capture buffer.
func setupSmallManagedRegion(t *testing.T, buf *bytes.Buffer, w, h, termRows int) *cursedRenderer {
	t.Helper()
	if h >= termRows {
		t.Fatalf("bad test setup: want h(%d) < termRows(%d)", h, termRows)
	}
	s := newCursedRenderer(buf, nil, w, termRows)

	// Render a view with exactly h content rows. h-1 newlines => h lines.
	content := strings.TrimSuffix(strings.Repeat("box\n", h), "\n")
	s.render(View{Content: content})
	if err := s.flush(false); err != nil {
		t.Fatalf("flush: %v", err)
	}

	if got := s.cellbuf.Height(); got != h {
		t.Fatalf("failed to establish managed-region height: cellbuf.Height()=%d, want %d (s.height=%d)", got, h, s.height)
	}
	if s.height != termRows {
		t.Fatalf("s.height=%d, want termRows=%d", s.height, termRows)
	}

	// Park cursor at home and clear captured setup bytes so the test inspects
	// only insertAbove output.
	s.scr.SetPosition(0, 0)
	buf.Reset()
	return s
}

// TestInsertAbovePagesNoClamp is the renderer-level (integration) confidence
// test for the stranding fix. With h < termRows established, a tall payload
// must be paged so that NO emitted CursorUp can clamp at the top of the screen.
//
// RED (pre-fix): insertAbove emits a single chunk and a single CursorUp of
// offset+h-1 which, for a tall payload, exceeds termRows-1 (proven by
// TestInsertAboveSingleChunkWouldClamp below).
//
// GREEN (post-fix): paging guarantees every CursorUp n <= termRows-1.
func TestInsertAbovePagesNoClamp(t *testing.T) {
	const (
		w        = 20
		h        = 2
		termRows = 6
	)
	var buf bytes.Buffer
	s := setupSmallManagedRegion(t, &buf, w, h, termRows)

	// A tall payload: 3*termRows lines, each fitting in width w.
	const nLines = 3 * termRows
	lines := make([]string, nLines)
	for i := range lines {
		lines[i] = "L" + strconv.Itoa(i)
	}
	payload := strings.Join(lines, "\n")

	if err := s.insertAbove(payload); err != nil {
		t.Fatalf("insertAbove: %v", err)
	}
	out := buf.String()

	// 1. No CursorUp may clamp: every n <= termRows-1.
	ups := parseCursorUps(out)
	if len(ups) == 0 {
		t.Fatalf("expected at least one CursorUp in output, got none: %q", out)
	}
	for _, n := range ups {
		if n > termRows-1 {
			t.Errorf("CursorUp(%d) > termRows-1 (%d): would clamp/strand. all ups=%v", n, termRows-1, ups)
		}
	}

	// 2. Paging engaged: more than one InsertLine (one per chunk).
	inserts := insertLineRe.FindAllString(out, -1)
	if len(inserts) <= 1 {
		t.Errorf("expected paging to emit >1 InsertLine (chunk), got %d: %q", len(inserts), out)
	}

	// 3. All payload lines appear, in order.
	idx := 0
	for _, line := range lines {
		found := strings.Index(out[idx:], line)
		if found < 0 {
			t.Fatalf("payload line %q not found in order after index %d; out=%q", line, idx, out)
		}
		idx += found + len(line)
	}
}

// TestInsertAboveSingleChunkWouldClamp documents (and locks in) the RED
// condition: if the SAME tall payload were emitted as a single chunk (the
// pre-fix behavior, modeled here via insertAboveChunk directly), the single
// CursorUp would exceed termRows-1 and clamp. This proves the fix is necessary
// and that the no-clamp assertion in TestInsertAbovePagesNoClamp is meaningful.
func TestInsertAboveSingleChunkWouldClamp(t *testing.T) {
	const (
		w        = 20
		h        = 2
		termRows = 6
	)
	var buf bytes.Buffer
	s := setupSmallManagedRegion(t, &buf, w, h, termRows)

	const nLines = 3 * termRows
	lines := make([]string, nLines)
	for i := range lines {
		lines[i] = "L" + strconv.Itoa(i)
	}

	// Emit as a single chunk, exactly as pre-fix insertAbove did.
	s.mu.Lock()
	err := s.insertAboveChunk(lines)
	s.mu.Unlock()
	if err != nil {
		t.Fatalf("insertAboveChunk: %v", err)
	}

	ups := parseCursorUps(buf.String())
	if len(ups) != 1 {
		t.Fatalf("expected exactly one CursorUp for a single chunk, got %v", ups)
	}
	// offset = nLines (all fit width) = 18; up = offset+h-1 = 19 > termRows-1 = 5.
	if ups[0] <= termRows-1 {
		t.Fatalf("expected single-chunk CursorUp(%d) to exceed termRows-1(%d) (the bug); it did not",
			ups[0], termRows-1)
	}
	t.Logf("RED confirmed: single-chunk CursorUp(%d) > termRows-1(%d) would clamp/strand", ups[0], termRows-1)
}
