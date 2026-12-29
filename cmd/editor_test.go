package cmd

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Ctrl-C reaches bbkt as well as the editor. The comment is then left
// unposted, the draft written so far is kept for --body-file, and the run
// exits 130. The editor here writes a line and interrupts its parent, then
// lingers briefly so the signal is delivered before it exits.
func TestAnInterruptInTheEditorKeepsTheDraftAndExits130(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not installed")
	}
	drafts := t.TempDir()
	t.Setenv("TMPDIR", drafts)
	script := filepath.Join(t.TempDir(), "interrupted-editor")
	body := "printf 'half a review\\n' > \"$1\"\nkill -INT \"$PPID\"\nsleep 0.2\n"
	if err := os.WriteFile(script, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	tty, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tty.Close() }()

	_, _, err = composeInEditor(t.Context(), []string{shell, script}, tty, nil)
	if !errors.Is(err, errInterrupted) {
		t.Fatalf("composeInEditor error = %v, want errInterrupted", err)
	}
	if got := exitCode(err); got != 130 {
		t.Errorf("exitCode = %d, want 130", got)
	}
	kept, err := filepath.Glob(filepath.Join(drafts, "bbkt-comment-*.md"))
	if err != nil || len(kept) != 1 {
		t.Fatalf("drafts kept = %v (%v), want one", kept, err)
	}
	text, err := os.ReadFile(kept[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(text)) != "half a review" {
		t.Errorf("kept draft = %q, want the line the editor wrote", text)
	}
}
