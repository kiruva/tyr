package fsutil

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The home directory is written as ~, by whole components only, and a home
// that is the root or missing abbreviates nothing.
func TestTilde(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("home comes from USERPROFILE there")
	}
	t.Setenv("HOME", "/home/ana")
	for in, want := range map[string]string{
		"/home/ana":         "~",
		"/home/ana/":        "~/",
		"/home/ana/src/tyr": "~/src/tyr",
		"/home/ana2/src":    "/home/ana2/src",
		"/home":             "/home",
		"/tmp/home/ana":     "/tmp/home/ana",
		"":                  "",
	} {
		if got := Tilde(in); got != want {
			t.Errorf("Tilde(%q) = %q, want %q", in, got, want)
		}
	}

	t.Setenv("HOME", "/")
	if got := Tilde("/etc"); got != "/etc" {
		t.Errorf("with home /, Tilde(/etc) = %q", got)
	}
	t.Setenv("HOME", "")
	if got := Tilde("/home/ana/src"); got != "/home/ana/src" {
		t.Errorf("with no home, Tilde = %q", got)
	}
}

// A home reached through a symlink is ~ by its own name and by the one it
// leads to, so a folder does not change how it is shown with the route taken.
func TestTildeThroughASymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges there")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, link := filepath.Join(dir, "real"), filepath.Join(dir, "link")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", link)
	for _, p := range []string{filepath.Join(link, "src"), filepath.Join(real, "src")} {
		if got := Tilde(p); got != "~/src" {
			t.Errorf("Tilde(%q) = %q, want ~/src", p, got)
		}
	}
}
