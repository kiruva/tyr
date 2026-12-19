package fsutil

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Tilde is path for showing, with the home directory written as ~, the way a
// shell prompt writes it: /Users/ana/src is ~/src. It is only ever for the
// screen. A path that is handed on — to a command, the cd file, the config —
// stays whole, since ~ means nothing inside quotes or to a program that does
// not expand it. Only whole components match, so /Users/ana2 stays as it is,
// and a home of / or none at all leaves every path alone. A home reached
// through a symlink matches by either name.
func Tilde(path string) string {
	for _, home := range homes() {
		switch {
		case path == home:
			return "~"
		case strings.HasPrefix(path, home) && os.IsPathSeparator(path[len(home)]):
			return "~" + path[len(home):]
		}
	}
	return path
}

// homeCache keeps the home directory and where it leads, worked out again
// only when $HOME changes: Tilde runs on every frame, and resolving a symlink
// is a trip to the disk.
var homeCache struct {
	sync.Mutex
	home  string
	names []string
}

// homes is the home directory as the user's environment names it and, when
// that is a symlink, as it resolves; empty when there is no home worth
// abbreviating.
func homes() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	homeCache.Lock()
	defer homeCache.Unlock()
	if home == homeCache.home && homeCache.names != nil {
		return homeCache.names
	}

	names := []string{}
	if clean := filepath.Clean(home); home != "" && filepath.Dir(clean) != clean {
		names = append(names, clean)
		if real, err := filepath.EvalSymlinks(clean); err == nil && real != clean {
			names = append(names, real)
		}
	}
	homeCache.home, homeCache.names = home, names
	return names
}
