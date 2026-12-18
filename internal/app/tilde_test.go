package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The screen writes the home folder as ~, but a command is handed the whole
// path: ~ inside the quotes it is put in would reach the program as a folder
// called ~.
func TestHomeIsTildeOnlyOnTheScreen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("home comes from USERPROFILE there")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	left, right := filepath.Join(home, "src"), filepath.Join(home, "backup")
	for _, d := range []string{left, right} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)

	m := twoPanes(t, left, right).(Model)
	screen := m.View()
	for _, want := range []string{"~/src", "~/backup"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the screen does not show %s:\n%s", want, screen)
		}
	}
	if strings.Contains(screen, home) {
		t.Errorf("the screen still shows the home folder in full:\n%s", screen)
	}
	if bar := m.statusBar(); !strings.Contains(bar, "~/src") {
		t.Errorf("the status bar does not show ~/src: %s", bar)
	}

	run := m.expandCommand("ls %d %D").run
	if !strings.Contains(run, left) || !strings.Contains(run, right) || strings.Contains(run, "~") {
		t.Errorf("the command runs as %q, want the whole paths", run)
	}
}

// Pressing : keeps the bar as it was shown: ~ while idle stays ~ to edit, and
// Enter on it goes where it says.
func TestAddressEditKeepsTheTilde(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("home comes from USERPROFILE there")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(home, "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)

	m := twoPanes(t, src, src)
	m = press(t, m, ":")
	app := m.(Model)
	if got := app.panes[0].AddrValue(); got != "~/src" {
		t.Errorf("the field opens as %q, want ~/src", got)
	}
	m = press(t, m, "enter")
	if got := m.(Model).panes[0].Path; got != src {
		t.Errorf("enter on ~/src went to %s, want %s", got, src)
	}
}
