package pane

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/kiruva/tyr/internal/fileops"
	"github.com/kiruva/tyr/internal/fsutil"
	"github.com/kiruva/tyr/internal/ui"
)

// The address bar is the pane's top line. It shows the current location while
// navigating and turns into a text input when the user edits it.

// EditingPath reports whether the address bar currently has focus.
func (m *Model) EditingPath() bool { return m.editingAddr }

// BeginEditPath focuses the address bar, seeded with the current location.
// The seed starts out selected, as in a browser: typing ~, / or a name
// replaces it, while a cursor key or backspace keeps it for editing.
func (m *Model) BeginEditPath() tea.Cmd {
	m.editingAddr, m.addrFresh = true, true
	if m.IsRemote() {
		m.addr.SetValue(m.host.Display(m.Path))
	} else {
		// As the bar shows it, ~ and all: resolve expands it again.
		m.addr.SetValue(fsutil.Tilde(m.baseDir()))
	}
	m.addr.CursorEnd()
	m.addrDir, m.addrList = "", nil // a fresh edit reads the folder afresh
	m.suggest()
	return m.addr.Focus()
}

// CancelEditPath abandons the edit and restores the displayed location.
func (m *Model) CancelEditPath() {
	m.stopEditPath()
}

// FinishEditPath closes the edit after the caller has already moved the pane.
func (m *Model) FinishEditPath() { m.stopEditPath() }

// AddrValue is the text currently typed in the address bar.
func (m *Model) AddrValue() string { return m.addr.Value() }

// SetAddrValue replaces the text in the address bar.
func (m *Model) SetAddrValue(s string) {
	m.addr.SetValue(s)
	m.addr.CursorEnd()
	m.addrFresh = false
}

// CommitEditPath jumps to the typed location. A directory is entered directly;
// a browsable archive is opened as a virtual tree. The edit stays open on
// failure so the user can correct the path.
func (m *Model) CommitEditPath() error {
	target, err := m.resolve(m.addr.Value())
	if err != nil {
		return err
	}
	fi, err := os.Stat(target)
	if os.IsNotExist(err) {
		return fmt.Errorf("no such directory: %s", target)
	}
	if err != nil {
		return err
	}

	switch {
	case fi.IsDir():
		m.archive, m.vpath, m.members = "", "", nil
		m.Path = target
		m.stopEditPath()
		m.enterDir()
		return nil
	case fileops.Browsable(filepath.Base(target)):
		if err := m.EnterArchive(target); err != nil {
			return err
		}
		m.stopEditPath()
		return nil
	default:
		return fmt.Errorf("not a directory: %s", target)
	}
}

// UpdateAddr forwards a message to the address input (typing, cursor blink).
func (m *Model) UpdateAddr(msg tea.Msg) tea.Cmd {
	before := m.addr.Value()
	if k, ok := msg.(tea.KeyMsg); ok {
		if m.addrFresh && k.Type == tea.KeyRunes {
			m.addr.SetValue("") // typing over the selected path
		}
		m.addrFresh = false
		if s := k.String(); s == "ctrl+w" || s == "alt+backspace" {
			m.deleteSegment()
			m.suggest()
			return nil
		}
	}
	var cmd tea.Cmd
	m.addr, cmd = m.addr.Update(msg)
	// The cursor blinks through here twice a second; only typing changes
	// what there is to complete.
	if m.addr.Value() != before {
		m.suggest()
	}
	return cmd
}

// deleteSegment removes the path segment before the cursor, and the separator
// after it: /home/me/dev/ becomes /home/me/. The input's own word delete
// splits on spaces, which in a path takes the whole thing.
func (m *Model) deleteSegment() {
	value := []rune(m.addr.Value())
	pos := min(m.addr.Position(), len(value))
	cut := pos
	for cut > 0 && isPathSep(value[cut-1]) {
		cut--
	}
	for cut > 0 && !isPathSep(value[cut-1]) {
		cut--
	}
	m.addr.SetValue(string(value[:cut]) + string(value[pos:]))
	m.addr.SetCursor(cut)
}

func isPathSep(r rune) bool { return r == '/' || r == os.PathSeparator }

func (m *Model) stopEditPath() {
	m.editingAddr, m.addrFresh = false, false
	m.addr.Blur()
	m.syncAddr()
}

// syncAddr keeps the bar showing the live location while not being edited.
func (m *Model) syncAddr() {
	if !m.editingAddr {
		m.addr.SetValue(m.displayPath())
		m.addr.CursorStart()
	}
}

// baseDir is the real directory the pane sits in — inside an archive that's the
// directory holding the archive file.
func (m *Model) baseDir() string {
	if m.archive != "" {
		return filepath.Dir(m.archive)
	}
	return m.Path
}

// resolve expands ~, environment variables and relative input into a full path.
func (m *Model) resolve(in string) (string, error) {
	p := strings.TrimSpace(os.ExpandEnv(strings.TrimSpace(in)))
	if p == "" {
		return "", fmt.Errorf("empty path")
	}
	if p == "~" || strings.HasPrefix(p, "~"+string(os.PathSeparator)) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(m.baseDir(), p)
	}
	return filepath.Clean(p), nil
}

// suggest offers tab-completion from the directories under whatever the user
// has typed so far.
func (m *Model) suggest() {
	if m.IsRemote() {
		// Completing against the local filesystem would be actively wrong here,
		// and completing remotely would mean a round trip per keystroke.
		m.addr.SetSuggestions(nil)
		return
	}

	value := m.addr.Value()
	dir, prefix := filepath.Split(value)
	if dir == "" {
		dir = "." + string(os.PathSeparator)
	}
	full, err := m.resolve(dir)
	if err != nil {
		m.addr.SetSuggestions(nil)
		return
	}

	if full != m.addrDir {
		entries, err := os.ReadDir(full)
		if err != nil {
			m.addrDir, m.addrList = "", nil
			m.addr.SetSuggestions(nil)
			return
		}
		m.addrDir, m.addrList = full, entries
	}
	entries := m.addrList

	var out []string
	for _, e := range entries {
		if !e.IsDir() && !fileops.Browsable(e.Name()) {
			continue
		}
		if !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		if strings.HasPrefix(e.Name(), ".") && !m.showHidden && prefix == "" {
			continue
		}
		s := dir + e.Name()
		if e.IsDir() {
			s += string(os.PathSeparator)
		}
		out = append(out, s)
	}
	sort.Strings(out)
	m.addr.SetSuggestions(out)
}

// addrView renders the top line: the location, or the input while editing.
func (m Model) addrView(width int, active bool) string {
	if m.editingAddr && m.addrFresh {
		return ui.AddrEdit.Width(width).Render(ui.Cursor.Render(ui.TruncTail(m.addr.Value(), width)))
	}
	if m.editingAddr {
		// The input scrolls the path to keep the cursor in sight, but while it
		// scrolls it can draw a cell or two past its width; wrapped, that would
		// put the end of the path on a line of its own. Cut it instead.
		return ui.AddrEdit.Width(width).Render(ansi.Truncate(m.addr.View(), width, ""))
	}
	style := ui.Faint
	if active {
		style = ui.Title
	}
	return style.Render(ui.TruncTail(m.displayPath(), width))
}
