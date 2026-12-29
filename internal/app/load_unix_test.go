//go:build !windows

package app

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// v on a named pipe used to open it for reading, which waits for a writer that
// may never come — on the UI thread, so the app froze for good. A pipe has
// nothing to show and is refused straight away, for the viewer and the editor.
func TestViewRefusesAPipe(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Skip("no named pipes here:", err)
	}
	for _, key := range []string{"v", "e"} {
		m := focusEntry(t, newInDir(t, dir), "pipe")
		m, cmd := keyPress(m, key)
		if cmd != nil {
			t.Fatalf("%s: a command was started to read the pipe", key)
		}
		app := m.(Model)
		if app.mode != modeNormal || !strings.Contains(app.errText, "not a regular file") {
			t.Errorf("%s: mode = %v errText = %q, want it refused", key, app.mode, app.errText)
		}
	}
}

// A file swapped for a named pipe after it was looked at: the info dialog's
// look at what it holds must not wait for a writer.
func TestFileKindDoesNotWaitOnAPipe(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(pipe, 0o644); err != nil {
		t.Skip("no named pipes here:", err)
	}
	done := make(chan string, 1)
	go func() { kind, _ := fileKind(pipe, 100); done <- kind }()
	select {
	case got := <-done:
		if got != "" {
			t.Errorf("a pipe was named %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fileKind is waiting on the pipe")
	}
}
