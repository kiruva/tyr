package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kiruva/tyr/internal/config"
)

// Folders on the command line open left then right, relative ones against
// the current directory, and win over the folders the last run left.
func TestStartPathsOpenInTheirPanes(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	for _, name := range []string{"a", "b", "saved"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	saved := filepath.Join(dir, "saved")
	cfg := config.Config{Startup: "last", Panes: [2]config.PaneState{{Path: saved}, {Path: saved}}}

	m, err := New().WithSession(cfg).WithStartPaths([]string{"a", filepath.Join(dir, "b") + "/"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := m.panes[0].Path, filepath.Join(dir, "a"); got != want {
		t.Errorf("left pane in %s, want %s", got, want)
	}
	if got, want := m.panes[1].Path, filepath.Join(dir, "b"); got != want {
		t.Errorf("right pane in %s, want %s", got, want)
	}

	// One folder moves the left pane only.
	m, err = New().WithSession(cfg).WithStartPaths([]string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if m.panes[0].Path != filepath.Join(dir, "a") || m.panes[1].Path != saved {
		t.Errorf("one folder: panes in %s and %s", m.panes[0].Path, m.panes[1].Path)
	}
}

// A folder that is not there, a file, or a third folder stops tyr with a
// message naming the problem, before the screen is taken over.
func TestStartPathsRefuseWhatTheyCannotOpen(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("file.txt", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for args, want := range map[string]string{
		"missing":  "no such folder: missing",
		"file.txt": "not a folder: file.txt",
		". . .":    "at most 2 folders",
	} {
		_, err := New().WithStartPaths(strings.Fields(args))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("tyr %s: error %v, want %q", args, err, want)
		}
	}
}

// A folder that is there but cannot be reached says why, rather than that it
// is not there.
func TestStartPathsSayWhyAFolderCannotBeOpened(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs Unix permissions that bind")
	}
	dir := t.TempDir()
	inner := filepath.Join(dir, "locked", "inner")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "locked"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "locked"), 0o755) })

	_, err := New().WithStartPaths([]string{inner})
	if err == nil || strings.Contains(err.Error(), "no such folder") || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("error %v, want one saying permission denied", err)
	}
}
