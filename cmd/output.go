package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/datapointchris/gotermboard/terminalcontrol"
	"github.com/spf13/cobra"
)

// writef writes text for a person to read, without its terminal control
// sequences. A title, a comment, a branch name and a server's error message are
// whatever someone else typed, and a terminal obeys an escape sequence in any of
// them: it can set the clipboard, retitle the window, or hide and fake lines.
// Newlines and tabs pass through. Every table and line goes through here, and
// --json output does not, so it keeps each value as stored.
//
// The write error is discarded deliberately: a failed write to stdout or
// stderr cannot be reported anywhere, because the stream that would carry the
// report is the one that failed. Doing it here keeps the explicit discard in one
// place instead of at every call site.
func writef(w io.Writer, format string, args ...any) {
	_, _ = io.WriteString(w, terminalcontrol.Strip(fmt.Sprintf(format, args...)))
}

// outf writes machine-consumable output to stdout and nothing else, so a caller
// parsing it never has to filter diagnostics out of the stream.
func outf(cmd *cobra.Command, format string, args ...any) {
	writef(cmd.OutOrStdout(), format+"\n", args...)
}

// infof writes progress, confirmations, and warnings to stderr.
func infof(cmd *cobra.Command, format string, args ...any) {
	writef(cmd.ErrOrStderr(), format+"\n", args...)
}

// clockTime writes an instant for a person to read, in the local zone with its
// abbreviation, as 2026-12-29 10:40 EST. A time with no zone cannot be placed by
// a reader in another zone. Every view formats its times here, so they read one
// way, and --json keeps the instant Bitbucket sent.
func clockTime(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04 MST")
}

func emitJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func newTable(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
}

// wrapLine breaks line at spaces into pieces of at most width runes. Each piece
// starts with the line's own leading whitespace, so a list item or an indented
// block keeps its shape. A word wider than the room keeps a piece to itself
// rather than being cut, because a cut URL or path no longer works when copied.
func wrapLine(line string, width int) []string {
	body := strings.TrimLeft(line, " \t")
	lead := line[:len(line)-len(body)]
	room := width - utf8.RuneCountInString(lead)
	var pieces []string
	for room > 0 {
		// The prefix holds room+1 runes, so a space just past the room still
		// ends a piece that fills it. Counting stops there, because counting the
		// whole rest of the line for each piece costs the square of its length.
		prefix, overflows := firstRunes(body, room+1)
		if !overflows {
			break
		}
		cut := strings.LastIndexByte(prefix, ' ')
		if cut <= 0 {
			cut = strings.IndexByte(body, ' ')
			if cut < 0 {
				break
			}
		}
		pieces = append(pieces, lead+strings.TrimRight(body[:cut], " "))
		body = strings.TrimLeft(body[cut:], " ")
	}
	if body == "" && len(pieces) > 0 {
		return pieces
	}
	return append(pieces, lead+body)
}

// firstRunes returns the first n runes of s, and reports whether s holds that
// many. It reads no further into s than those runes.
func firstRunes(s string, n int) (string, bool) {
	for i := range s {
		if n == 0 {
			return s[:i], true
		}
		n--
	}
	return s, n == 0
}

// clip truncates to width, because a wrapped row is two rows and a table of
// wrapped rows is unreadable.
func clip(s string, width int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len([]rune(s)) <= width {
		return s
	}
	return string([]rune(s)[:width-1]) + "…"
}
