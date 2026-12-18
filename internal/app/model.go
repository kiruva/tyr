// Package app is the root Bubble Tea model wiring the two panes together.
package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/kiruva/tyr/internal/app/keymap"
	"github.com/kiruva/tyr/internal/app/theme"
	"github.com/kiruva/tyr/internal/config"
	"github.com/kiruva/tyr/internal/editor"
	"github.com/kiruva/tyr/internal/fileops"
	"github.com/kiruva/tyr/internal/pane"
)

// mode is the top-level input mode / modal state.
type mode int

const (
	modeNormal      mode = iota // navigating the panes
	modeAddress                 // typing a path into the active pane's address bar
	modeConfirm                 // awaiting y/n on a pending operation
	modeProgress                // an operation is running
	modeView                    // read-only text pager
	modeEdit                    // the text editor
	modeHelp                    // keybinding overlay
	modeCaps                    // capabilities overlay: what the tools on PATH allow
	modeTheme                   // theme picker overlay
	modeConn                    // ssh connection picker / form / password prompt
	modeCreate                  // naming a new file or directory
	modeRenameOne               // renaming the highlighted entry
	modeRename                  // the batch rename tool
	modePack                    // the pack dialog: format, level, password, name
	modeUnpackPw                // password prompt for an encrypted archive
	modeConvert                 // the audio conversion dialog: format and quality
	modeRotate                  // rotating or flipping images
	modeFilter                  // typing a filter that narrows the active pane
	modeFind                    // the find tool: query form, search, hit list
	modeSelectMask              // selecting or deselecting entries by mask
	modeConflict                // a destination exists: overwrite, skip, keep both?
	modeProps                   // file properties, with the permissions editable
	modeSync                    // the compare-and-synchronize tool
	modeBookmarks               // the bookmark list
	modeBookmarkAdd             // naming a new bookmark
	modeCommand                 // typing a shell command to run
	modeRunning                 // a shell command is running
	modeKeys                    // the key editor
)

// editTarget records what an edit session is writing back to.
type editTarget struct {
	realPath string // set for a real file on disk
	archive  string // set for an archive member
	member   string // in-archive path (with archive)
	title    string // display name

	// stamp is the file's size and time when it was opened or last saved;
	// a save finding it different stops once to say so (see saveEditor).
	stamp     fileStamp
	overwrite bool // the next save goes through regardless: it was warned about
}

// Model is the top-level application state.
//
// Receivers here are deliberately mixed, which is the one place this package
// departs from the usual "pick one and stick to it". The Elm loop hands the
// model in and takes it back out by value, so anything on the Update or View
// path is a value receiver:
//
//	func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd)
//	func (m Model) onNormalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd)
//
// Helpers that exist purely to mutate several fields at once take a pointer, so
// the caller is not left threading a returned copy through three statements:
//
//	func (m *Model) resizePanes()
//	func (m *Model) beginOp(op fileops.Op)
//
// The rule that keeps the two safe together: a pointer-receiver helper may only
// ever be called from a value-receiver method that goes on to return its own m.
// Calling one and then returning anything else would mutate a copy and throw it
// away, silently. No method is declared both ways, which is what makes the split
// legible at the call site.
type Model struct {
	panes  [2]pane.Model
	active int // 0 = left, 1 = right
	width  int
	height int
	keys   keymap.Map

	mode mode

	// operation state
	pending        fileops.Job // job awaiting confirmation
	willOverwrite  bool        // pending job would clobber existing files
	convertInPlace bool        // pending conversion strips images where they are
	progress       fileops.Progress
	progressCh     <-chan fileops.Event
	errText        string

	// cancelOp stops the job that is running now, and cancelling reports that
	// it has been asked to stop but has not finished unwinding yet — a job is
	// never abandoned, only asked, so there is a moment between the two.
	cancelOp   context.CancelFunc
	cancelling bool

	noticeText string // non-error banner, cleared by the next keypress

	// view/edit state
	viewport   viewport.Model
	viewTitle  string
	viewer     viewerState
	editor     editor.Model
	edit       editTarget
	editStatus string // transient footer message ("saved", etc.)
	editJSON   bool   // the tools menu is open in the footer
	editAs     saveAs // the save-as prompt in the footer
	loadSeq    int    // the open being waited for; an older reply is dropped

	sizes [2]sizing // directory sizes being measured, per pane

	// how far the help and capabilities overlays are scrolled, for a terminal
	// too short to hold either of them at once
	overlayScroll int

	// the theme picker, which owns its own state; see internal/app/theme
	theme theme.Model

	// ssh connection modal state
	conn connState

	// new file / new folder prompt state
	create createState

	// pack dialog, and the password prompt an encrypted archive triggers
	pack     packState
	unpackPw unpackPwState

	// the audio conversion dialog
	convert convertState

	// the rotate / flip dialog
	rotate rotateState

	// rename state: the one-field prompt and the batch tool
	renOne renameOneState
	ren    renameState

	// what can be put back, most recent last, whether the job running now is
	// one of those reversals, and how many of its files it leaves alone
	// because they changed since
	undoStack []undoEntry
	undoing   bool
	undoLeft  int

	// the collision question a copy or move is currently blocked on
	conflict conflictState

	// the properties dialog, with the permissions field in it
	props propsState

	// the compare-and-synchronize tool
	sync syncState

	// bookmarks: the list, and the prompt that adds one
	bookmarks   bookmarkState
	bookmarkAdd bookmarkAddState

	// the shell command prompt and the run it starts
	command commandState

	// the key editor, which owns its own state; see internal/app/keymap
	keyEdit keymap.Editor

	// the last mouse click, for telling a double one from two singles
	lastClick clickRecord

	// deleteToTrash sends a delete to the desktop trash rather than unlinking
	deleteToTrash bool

	// narrowing the view: the filter prompt, the find tool, the mask prompt
	filter  filterState
	find    findState
	selMask selectMaskState
}

// New constructs the app with both panes rooted at the current directory.
func New() Model {
	wd, err := os.Getwd()
	if err != nil {
		wd = string(os.PathSeparator)
	}

	return Model{
		panes:         [2]pane.Model{pane.New(wd), pane.New(wd)},
		active:        0,
		keys:          keymap.Default(),
		viewport:      viewport.New(0, 0),
		editor:        editor.New(),
		deleteToTrash: true, // the config can turn it off; see WithSession
	}
}

// WithSession restores the view each pane was left in on the last run: its sort
// order and hidden-file setting always, and the directory it was in when the
// config asks for that. A directory that has since gone away is skipped, so a
// removed mount cannot stop the app from starting.
func (m Model) WithSession(cfg config.Config) Model {
	m.deleteToTrash = cfg.TrashDeletes()

	if len(cfg.Keys) > 0 {
		binds, unknown := keymap.FromConfig(cfg.Keys)
		m.keys = keymap.From(binds)
		if len(unknown) > 0 {
			// A misspelled action would otherwise do nothing at all, quietly.
			m.noticeText = "config: no such key action: " + strings.Join(unknown, ", ")
		}
	}

	restore := cfg.RestorePaths()
	for i := range m.panes {
		saved := cfg.Panes[i]

		sort, ok := pane.ParseSort(saved.Sort)
		if !ok {
			sort = pane.SortName
		}
		m.panes[i].SetView(sort, saved.Hidden)

		if restore && saved.Path != "" {
			_ = m.panes[i].GoTo(saved.Path) // gone or unreadable: stay on the default
		}
	}
	return m
}

// WithStartPaths opens the folders named on the command line, the first in the
// left pane and the second in the right. They win over the session's: asking
// for a folder by name is the newer wish. A folder that is not there is an
// error rather than a quiet fallback, since the user typed it a moment ago.
func (m Model) WithStartPaths(paths []string) (Model, error) {
	if len(paths) > len(m.panes) {
		return m, fmt.Errorf("at most %d folders, one for each pane", len(m.panes))
	}
	for i, path := range paths {
		abs, err := filepath.Abs(path)
		if err != nil {
			return m, err
		}
		fi, err := os.Stat(abs)
		var pathErr *os.PathError
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return m, fmt.Errorf("no such folder: %s", path)
		case errors.As(err, &pathErr):
			// There, or not ruled out, but not to be reached: say why.
			return m, fmt.Errorf("cannot open %s: %w", path, pathErr.Err)
		case err != nil:
			return m, fmt.Errorf("cannot open %s: %w", path, err)
		case !fi.IsDir():
			return m, fmt.Errorf("not a folder: %s", path)
		}
		if err := m.panes[i].GoTo(filepath.Clean(abs)); err != nil {
			return m, err
		}
	}
	return m, nil
}

// saveSession records where the panes are and how they are showing things, for
// the next run to restore. It is best-effort: the app is on its way out, and
// there is nowhere left to show an error about a config file.
func (m Model) saveSession() {
	var state [2]config.PaneState
	for i := range m.panes {
		p := &m.panes[i]
		state[i] = config.PaneState{Sort: p.SortModeLabel(), Hidden: p.HiddenShown()}

		switch {
		case p.IsRemote():
			// The connection is not restored, so neither is the location.
		case p.InArchive():
			state[i].Path = filepath.Dir(p.ArchivePath())
		default:
			state[i].Path = p.Path
		}
	}
	_ = config.SaveSession(state)
}

// WithNotice seeds the status bar with a one-off message, shown until the first
// keypress. It is how startup work done before the program runs — a migrated
// config directory, say — gets in front of the user, since anything printed
// before the alt screen opens is not visible until after the app exits.
func (m Model) WithNotice(text string) Model {
	switch {
	case text == "":
	case m.noticeText == "":
		m.noticeText = text
	default:
		// Startup can have more than one thing to say; neither should win.
		m.noticeText += " · " + text
	}
	return m
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd { return nil }
