package app

import (
	"os"
	"path/filepath"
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
