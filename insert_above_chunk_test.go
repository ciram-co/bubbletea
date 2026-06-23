package tea

import (
	"bytes"
	"testing"
)

// TestInsertAboveCharacterization pins down the exact bytes that insertAbove
// emits for a small, fitting payload. It is a behavior-preserving safety net
// for the extraction of insertAboveChunk (Task 2) and the paging change
// (Task 3): both must keep these bytes identical for a payload that fits.
//
// Geometry (Task 3): the managed region height h must be STRICTLY LESS than the
// terminal row count termRows, matching real use (the managed region is the
// bottom box, not the whole screen). We construct a renderer with
// termRows=s.height=12 and then flush a 6-row View so flush() resizes
// s.cellbuf down to 6 (see setupSmallManagedRegion / (*cursedRenderer).flush).
// This gives:
//
//	w, h, termRows = 20, 6, 12
//	capRows        = termRows-h = 6
//	y              = 0           -> down = h-y-1 = 5
//	lines          = [line1 line2]
//	offset         = 2           (neither line exceeds w=20, so no wrap rows)
//	up             = offset+h-1  = 7
//
// offset(2) <= capRows(6), so the payload stays a SINGLE chunk and the bytes
// are identical to the pre-paging path: this is the no-behavior-change
// guarantee for a fitting payload. (Using h==termRows would force capRows to be
// clamped to 1 and page the 2 lines into two chunks; we deliberately avoid that
// degenerate geometry here.)
func TestInsertAboveCharacterization(t *testing.T) {
	var buf bytes.Buffer
	s := setupSmallManagedRegion(t, &buf, 20, 6, 12)

	if err := s.insertAbove("line1\nline2"); err != nil {
		t.Fatalf("insertAbove returned error: %v", err)
	}

	// Golden bytes. Sequence (see insertAbove):
	//   \r                 carriage return
	//   ESC[5B             CursorDown(down=5)
	//   \n\n               Repeat("\n", offset=2)
	//   ESC[7A             CursorUp(up=offset+h-1=7)
	//   ESC[2L             InsertLine(offset=2)
	//   line1 ESC[K \r\n   first line + EraseLineRight + CRLF
	//   line2 ESC[K \r\n   second line + EraseLineRight + CRLF
	const want = "\r" +
		"\x1b[5B" +
		"\n\n" +
		"\x1b[7A" +
		"\x1b[2L" +
		"line1\x1b[K\r\n" +
		"line2\x1b[K\r\n"

	if got := buf.String(); got != want {
		t.Errorf("insertAbove emitted unexpected bytes\n got: %q\nwant: %q", got, want)
	}
}
