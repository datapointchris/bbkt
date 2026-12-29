package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
)

// editorCommand resolves $VISUAL, then $EDITOR, to a command line whose binary
// is on PATH. It runs before anything the editor would be opened for, so a
// missing editor is refused before any work rests on it.
//
// The variable may carry arguments ("code --wait", "emacsclient -nw"), so it is
// split and only its first word is looked up.
func editorCommand() ([]string, error) {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	parts := strings.Fields(editor)
	if len(parts) == 0 {
		return nil, fmt.Errorf("no editor configured — set $VISUAL or $EDITOR")
	}
	binary, err := exec.LookPath(parts[0])
	if err != nil {
		return nil, fmt.Errorf("editor not found on PATH: %s", parts[0])
	}
	return append([]string{binary}, parts[1:]...), nil
}

// openTerminal opens the controlling terminal for the editor to draw on and
// read from. bbkt's own stdout may be a pipe carrying --json, and an editor
// drawing there would hide itself from the user and corrupt the output.
func openTerminal() (*os.File, error) {
	return os.OpenFile("/dev/tty", os.O_RDWR, 0)
}

// errInterrupted marks a run in which Ctrl-C reached bbkt while the editor held
// the terminal. exitCode answers it with 130, the shell's code for an interrupt.
var errInterrupted = errors.New("interrupted while the editor was open")

// runEditor opens path in the editor in the foreground, on tty. A terminal
// editor blocks until it closes; a GUI editor returns at once unless told to
// wait.
//
// Ctrl-C reaches every process in the terminal's foreground group, the editor
// and bbkt alike. bbkt still has work once the editor exits, so it catches the
// interrupt rather than dying on it, and reports it as errInterrupted whatever
// the editor exited with. Caught rather than ignored, because an ignored signal
// stays ignored in the editor it starts.
func runEditor(ctx context.Context, editor []string, tty *os.File, path string) error {
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	defer signal.Stop(interrupted)

	editing := exec.CommandContext(ctx, editor[0], append(editor[1:], path)...)
	editing.Stdin, editing.Stdout, editing.Stderr = tty, tty, tty
	err := editing.Run()
	select {
	case <-interrupted:
		if err != nil {
			return fmt.Errorf("%w (%w)", errInterrupted, err)
		}
		return errInterrupted
	default:
		return err
	}
}
