// Package ui is the interactive review in the terminal.
package ui

import (
	"context"
	"maps"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"

	"github.com/aholstenson/quickreview/internal/diff"
	"github.com/aholstenson/quickreview/internal/git"
	"github.com/aholstenson/quickreview/internal/highlight"
	"github.com/aholstenson/quickreview/internal/review"
)

type panel int

const (
	panelFiles panel = iota
	panelCommits
	panelComments
	panelDiff
)

type mode int

const (
	modeNormal mode = iota
	modeEdit
	modePreview
	modeHelp
	modePicker
	modeDelete
	modeFind
)

// scope selects the changes on the screen. The zero value is the whole branch.
type scope struct {
	work bool
	// since is true for the changes after the last review.
	since  bool
	commit string
}

// Options are the start options of the program.
type Options struct {
	// Base is the branch from the command line, or empty.
	Base     string
	Theme    string
	Settings Settings
}

// Model is the state of the program.
type Model struct {
	ctx  context.Context
	repo *git.Repo
	// next is the repository for the branch that the user switches to. It
	// replaces repo when its changes are there.
	next *git.Repo
	// startRoot is the worktree where the program started. The base from the
	// command line is only for this worktree.
	startRoot string
	opts      Options
	settings  Settings

	theme      *theme
	themeKnown bool
	// modifiedEnter is true when the terminal can report shift+enter.
	modifiedEnter bool
	width         int
	height        int
	now           func() time.Time
	// after sends a message later. Tests replace it.
	after func(time.Duration, tea.Msg) tea.Cmd
	// steadyCursor stops the blinking of the text cursor.
	steadyCursor bool

	snap    *git.Snapshot
	store   *review.Store
	loading bool
	// watch looks for changes on a schedule.
	watch watchState
	// reload is true when a new load must start after the current load.
	reload  bool
	loadErr error

	display         display
	hideUncommitted bool
	hideResolved    bool
	scope           scope
	doc             *document
	docs            documents
	// partLoading is true while git reads a part that is not in docs.
	partLoading bool
	// smallPart is the size of a part that is always in docs.
	smallPart  int
	commitDocs map[string]*document
	// commitLoading is the commit that git reads now. Only one load runs at a
	// time, because the user can go through many commits quickly.
	commitLoading string
	// viewed has the fingerprints from the store.
	viewed map[string]bool
	// branchFileRows is the height of the file list for the whole branch.
	branchFileRows int
	folded         map[string]bool
	rows           *rowSet
	rowWidth       int

	mode       mode
	focus      panel
	sideTab    panel
	cursor     int
	top        int
	selection  *linePos
	lists      [3]list
	listStates [3]listState

	draft       *review.Comment
	draftBody   string
	editor      textarea.Model
	discardNext bool
	// pendingNote is a comment to show when its commit is ready.
	pendingNote string

	preview     previewState
	helpTop     int
	picker      pickerState
	deleteID    string
	find        findState
	toast       toast
	toastSerial int

	hits  []hit
	mouse mouseState
}

// list is the cursor and the scroll position of a side panel.
type list struct{ cursor, top int }

type toast struct {
	id          int
	title, text string
	isError     bool
}

// hit is an area of the screen that reacts to a click.
type hit struct {
	area   rect
	action func() tea.Cmd
}

// New returns the start state.
func New(ctx context.Context, repo *git.Repo, opts Options) *Model {
	m := &Model{
		ctx: ctx, repo: repo, startRoot: repo.Root, opts: opts, settings: opts.Settings,
		theme: &darkTheme, now: time.Now, loading: true,
		commitDocs: map[string]*document{}, folded: map[string]bool{},
		focus: panelDiff, smallPart: smallPart,
		after: func(d time.Duration, msg tea.Msg) tea.Cmd {
			return tea.Tick(d, func(time.Time) tea.Msg { return msg })
		},
	}
	switch opts.Theme {
	case "light":
		m.theme, m.themeKnown = &lightTheme, true
	case "dark":
		m.themeKnown = true
	}
	return m
}

type loadedMsg struct {
	// scheduled is true when the user did not ask for the load.
	scheduled bool

	// repo is the repository that the load read.
	repo     *git.Repo
	snap     *git.Snapshot
	docs     documents
	store    *review.Store
	anchored []review.Comment
	notice   string
	err      error
}

type commitMsg struct {
	hash string
	doc  *document
	err  error
}

type highlightMsg struct {
	file  *docFile
	spans [][][]highlight.Span
}

type toastDoneMsg struct{ id int }

// Init starts the first load.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.load(), m.nextTick()}
	if !m.themeKnown {
		cmds = append(cmds, tea.RequestBackgroundColor)
	}
	return tea.Batch(cmds...)
}

// load reads the branch, and moves the comments to the new lines.
func (m *Model) load() tea.Cmd {
	m.loading = true
	ctx, repo := m.ctx, m.repo
	if m.next != nil {
		repo = m.next
	}
	base := ""
	if m.atStart(repo) {
		base = m.opts.Base
	}
	keep := keepParts{screen: m.part(), display: m.display, lines: m.smallPart}
	if m.snap != nil {
		return func() tea.Msg { return readBranch(ctx, repo, base, keep, nil) }
	}
	return func() tea.Msg {
		// The buffer has room for all messages, so that the load can always
		// end.
		steps := make(chan tea.Msg, 8)
		go func() {
			steps <- readBranch(ctx, repo, base, keep, func(o outlineMsg) { steps <- o })
		}()
		var next tea.Cmd
		next = func() tea.Msg {
			msg := <-steps
			if o, ok := msg.(outlineMsg); ok {
				o.next = next
				return o
			}
			return msg
		}
		return next()
	}
}

// atStart is true for the worktree where the program started.
func (m *Model) atStart(repo *git.Repo) bool { return repo.OnDisk() && repo.Root == m.startRoot }

// outlineMsg has the parts of the branch that git reads quickly.
type outlineMsg struct {
	snap  *git.Snapshot
	docs  documents
	store *review.Store
	// next waits for the next part.
	next tea.Cmd
}

// readBranch loads the branch. When outline is not nil, it gets the first parts
// before the load ends.
func readBranch(ctx context.Context, repo *git.Repo, from string, keep keepParts, outline func(outlineMsg)) loadedMsg {
	msg := loadedMsg{repo: repo}
	base := from
	branch, detached, err := repo.CurrentBranch(ctx)
	if err == nil {
		if msg.store, msg.err = review.OpenStore(repo.CommonDir, branch, detached); msg.err != nil {
			return msg
		}
		if base == "" {
			base = msg.store.Data.Base
		}
	}
	var since git.Point
	if msg.store != nil {
		since = point(msg.store)
	}
	var show func(*git.Snapshot)
	if outline != nil && msg.store != nil {
		store := msg.store
		show = func(s *git.Snapshot) { outline(outlineMsg{snap: s, docs: newDocuments(s, keep), store: store}) }
	}
	msg.snap, msg.err = repo.LoadWithOutline(ctx, base, since, show)
	if msg.err != nil && from == "" && base != "" {
		// The saved base can be a branch that does not exist now.
		if msg.snap, msg.err = repo.LoadWithOutline(ctx, "", since, show); msg.err == nil {
			msg.notice = "The branch " + base + " is gone. Now compared with " + msg.snap.Base + "."
		}
	}
	if msg.err != nil {
		return msg
	}
	if msg.store == nil {
		if msg.store, msg.err = review.OpenStore(repo.CommonDir, msg.snap.Branch, msg.snap.Detached); msg.err != nil {
			return msg
		}
	}
	msg.docs = newDocuments(msg.snap, keep)
	if doc := *msg.docs.part(keep.screen); doc != nil {
		doc.prepare(ctx, repo, keep.display)
	}
	msg.anchored = review.Reanchor(msg.store.Data.Comments, source(ctx, repo, msg.snap, msg.store.Data.Comments))
	go warmLanguages(msg.anchored)
	return msg
}

// point returns the files of the last review.
func point(s *review.Store) git.Point {
	if r := s.Data.Reviewed; r != nil {
		return git.Point{Tree: r.Tree, MergeBase: r.MergeBase, Head: r.Head}
	}
	return git.Point{}
}

// partial is true while only the outline of the branch is there.
func (m *Model) partial() bool { return m.snap != nil && m.snap.Detail != git.DetailFull }

// showOutline shows the lists before the diff is there.
func (m *Model) showOutline(msg outlineMsg) tea.Cmd {
	m.loadErr = nil
	m.snap, m.docs, m.store = msg.snap, msg.docs, msg.store
	m.branchFileRows = treeHeight(m.snap.All)
	if m.snap.Detail == git.DetailCommits {
		// Most branches that need this have more files than rows.
		m.branchFileRows = m.height
	}
	return m.showScope()
}

// warmLanguages finds the languages of the comments. The search is slow, and
// the preview needs all of them at the same time.
func warmLanguages(comments []review.Comment) {
	for i := range comments {
		highlight.Language(comments[i].Path)
	}
}

// source gives the files to the comments. It reads the old files of all
// comments with one git command.
func source(ctx context.Context, repo *git.Repo, s *git.Snapshot, comments []review.Comment) review.Source {
	src := review.Source{All: s.All, Commits: map[string]bool{}}
	for _, c := range s.Commits {
		src.Commits[c.Hash] = true
	}
	type key struct {
		side review.Side
		path string
	}
	type value struct {
		text string
		ok   bool
	}
	cache := map[key]value{}
	old := map[string]bool{}
	for i := range comments {
		if c := &comments[i]; c.Side == review.Old && c.Commit == "" {
			old[c.Path] = true
		}
	}
	if len(old) > 0 {
		for i := range s.All {
			if f := &s.All[i]; old[f.Path] && f.OldPath != f.Path {
				old[f.OldPath] = true
			}
		}
		for p, text := range repo.Contents(ctx, s.MergeBase, slices.Collect(maps.Keys(old))) {
			cache[key{review.Old, p}] = value{text, true}
		}
	}
	src.Content = func(side review.Side, path string) (string, bool) {
		k := key{side, path}
		v, found := cache[k]
		if !found {
			rev := git.WorkTree
			if side == review.Old {
				rev = s.MergeBase
			}
			v.text, v.ok = repo.Content(ctx, rev, path)
			cache[k] = v
		}
		return v.text, v.ok
	}
	return src
}

// Update handles one message.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
	gaps := m.showOpened()
	return m, tea.Batch(cmd, gaps, m.askHighlight())
}

func (m *Model) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.rebuild()
		return nil
	case tea.BackgroundColorMsg:
		if !m.themeKnown {
			m.themeKnown = true
			if !msg.IsDark() {
				m.theme = &lightTheme
			}
			m.styleEditor()
			m.buildPreview()
		}
		return nil
	case tea.KeyboardEnhancementsMsg:
		m.modifiedEnter = msg.SupportsKeyDisambiguation()
		return nil
	case tea.FocusMsg:
		// The code can change while the user works with the agent.
		m.watch.blurred = false
		return tea.Batch(m.nextTick(), m.check(false))
	case tea.BlurMsg:
		m.watch.blurred = true
		return nil
	case tickMsg:
		return m.tick(msg)
	case checkedMsg:
		return m.checked(msg)
	case outlineMsg:
		return tea.Batch(m.showOutline(msg), msg.next)
	case loadedMsg:
		return m.loaded(msg)
	case commitMsg:
		return m.commitLoaded(msg)
	case partMsg:
		return m.partLoaded(msg)
	case gapsMsg:
		return m.gapsLoaded(msg)
	case highlightMsg:
		msg.file.spans = msg.spans
		return nil
	case toastDoneMsg:
		if m.toast.id == msg.id {
			m.toast = toast{}
		}
		return nil
	case copiedMsg:
		return m.copied(msg)
	case reviewedMsg:
		return m.reviewed(msg)
	case baseMsg:
		return m.baseLoaded(msg)
	case reviewMsg:
		return m.reviewOpened(msg)
	case branchesMsg:
		return m.openPicker(msg)
	case editedMsg:
		return m.externalEditDone(msg)
	case openedMsg:
		return m.opened(msg)
	case tea.MouseMsg:
		return m.handleMouse(msg)
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	switch m.mode {
	case modeEdit:
		return m.updateEditor(msg)
	case modePicker:
		return m.updatePicker(msg)
	case modeFind:
		return m.updateFind(msg)
	}
	return nil
}

// refresh reads the repository again. It keeps the position on the screen.
func (m *Model) refresh() tea.Cmd {
	if m.loading {
		m.reload = true
		return nil
	}
	return m.load()
}

func (m *Model) loaded(msg loadedMsg) tea.Cmd {
	m.loading = false
	var next tea.Cmd
	if m.reload {
		m.reload = false
		next = m.load()
	}
	switched := msg.repo != m.repo
	if switched {
		if msg.repo != m.next {
			// The user selected a different branch during the load.
			return next
		}
		m.next = nil
		if msg.err != nil {
			return tea.Batch(next, m.fail(msg.err))
		}
		if m.draft != nil || m.mode == modeDelete {
			// The comment belongs to the branch on the screen.
			return tea.Batch(next, m.say("Still on "+clean(m.snap.Branch), "Finish the comment, then press B again."))
		}
		m.leaveBranch()
		m.repo = msg.repo
	}
	if msg.scheduled && m.busy() {
		// The user started to work during the load. A later check finds the
		// changes again.
		return next
	}
	m.watch.failed = git.State{}
	if msg.err != nil {
		m.watch.failed = m.watch.seen
		if m.snap == nil || m.partial() {
			m.loadErr = msg.err
			m.snap, m.doc, m.rows = nil, nil, nil
			m.scope, m.mode = scope{}, modeNormal
			return next
		}
		return tea.Batch(next, m.fail(msg.err))
	}
	first := m.snap == nil || m.partial() || switched
	m.loadErr = nil
	if !first && m.snap.Branch != msg.snap.Branch {
		m.scope = scope{}
		m.commitDocs = map[string]*document{}
	}
	m.snap, m.docs, m.store = msg.snap, msg.docs, msg.store
	m.branchFileRows = treeHeight(m.snap.All)
	// The user can save a comment while the load runs. The store in the message
	// does not have that comment.
	err := m.store.Reload()
	if err == nil && anchorsChanged(&m.store.Data, msg.anchored) {
		err = m.store.Update(func(d *review.Data) { applyAnchors(d, msg.anchored) })
	}
	if m.scope.commit != "" && !slices.ContainsFunc(m.snap.Commits, func(c git.Commit) bool { return c.Hash == m.scope.commit }) {
		m.scope = scope{}
	}
	if m.scope.work && len(m.snap.Work) == 0 || m.scope.since && !m.hasSince() {
		m.scope = scope{}
	}
	if first && (m.doc == nil || m.doc.partial) {
		// The files are at the same place in the outline, and the selected file
		// stays at the top.
		m.setDocument(m.docs.all)
		m.showFile(m.currentFile())
	}
	cmd := m.showScope()
	if err != nil {
		cmd = tea.Batch(cmd, m.fail(err))
	} else if msg.notice != "" {
		cmd = tea.Batch(cmd, m.say("Base branch", msg.notice))
	}
	return tea.Batch(next, cmd)
}

func anchorsChanged(d *review.Data, anchored []review.Comment) bool {
	return slices.ContainsFunc(anchored, func(a review.Comment) bool {
		c := d.Get(a.ID)
		return c != nil && (a.Path != c.Path || a.Start != c.Start || a.End != c.End ||
			a.Uncommitted != c.Uncommitted || a.Outdated != c.Outdated)
	})
}

// applyAnchors changes only the position. The user can edit a comment while
// the load runs.
func applyAnchors(d *review.Data, anchored []review.Comment) {
	for _, a := range anchored {
		if c := d.Get(a.ID); c != nil {
			c.Path, c.Start, c.End = a.Path, a.Start, a.End
			c.Uncommitted, c.Outdated = a.Uncommitted, a.Outdated
		}
	}
}

// showScope puts the changes of the current scope on the screen.
func (m *Model) showScope() tea.Cmd {
	if m.snap == nil {
		return nil
	}
	m.selection = nil
	m.syncCommit()
	s := m.snap
	switch {
	case m.scope.commit != "":
		doc := m.commitDocs[m.scope.commit]
		if doc == nil {
			i := slices.IndexFunc(s.Commits, func(c git.Commit) bool { return c.Hash == m.scope.commit })
			if i < 0 || m.commitLoading != "" {
				// The end of the current load starts the next load.
				return nil
			}
			return m.loadCommit(s.Commits[i])
		}
		m.setDocument(doc)
	default:
		p := m.part()
		doc := *m.docs.part(p)
		if doc == nil {
			return m.loadPart(p)
		}
		m.setDocument(doc)
	}
	return nil
}

// part returns the part of the branch that the scope needs.
func (m *Model) part() part {
	switch {
	case m.scope.commit != "":
		return partNone
	case m.scope.since:
		return partSince
	case m.scope.work:
		return partWork
	case m.hideUncommitted:
		return partCommitted
	}
	return partNone
}

// partMsg has a part of the branch that was too large to keep.
type partMsg struct {
	snap *git.Snapshot
	part part
	doc  *document
	err  error
}

// loadPart reads a part of the branch. The diff on the screen stays until the
// part is there.
func (m *Model) loadPart(p part) tea.Cmd {
	if m.partLoading {
		// The end of the current load starts the next load.
		return nil
	}
	m.partLoading = true
	ctx, repo, s, show := m.ctx, m.repo, m.snap, m.display
	return func() tea.Msg {
		read, document := repo.CommittedDiff, committedDocument
		switch p {
		case partWork:
			read, document = repo.WorkDiff, workDocument
		case partSince:
			read, document = repo.SinceDiff, sinceDocument
		}
		files, err := read(ctx, s)
		if err != nil {
			return partMsg{snap: s, part: p, err: err}
		}
		doc := document(s, files)
		doc.prepare(ctx, repo, show)
		return partMsg{snap: s, part: p, doc: doc}
	}
}

func (m *Model) partLoaded(msg partMsg) tea.Cmd {
	m.partLoading = false
	var cmd tea.Cmd
	switch {
	case msg.snap != m.snap:
		// The branch changed while git was busy.
	case msg.err != nil:
		cmd = m.fail(msg.err)
		if m.part() == msg.part {
			m.scope, m.hideUncommitted = scope{}, false
			return tea.Batch(cmd, m.showScope())
		}
	default:
		*m.docs.part(msg.part) = msg.doc
	}
	p := m.part()
	if m.snap == nil || p == partNone || *m.docs.part(p) == m.doc {
		// The user went to different changes while git was busy.
		return cmd
	}
	return tea.Batch(cmd, m.showScope())
}

// maxCommitDocs is the number of commits that stay in memory.
const maxCommitDocs = 100

func (m *Model) commitLoaded(msg commitMsg) tea.Cmd {
	m.commitLoading = ""
	if msg.err != nil {
		if m.scope.commit == msg.hash {
			m.scope = scope{}
		}
		return tea.Batch(m.fail(msg.err), m.showScope())
	}
	if len(m.commitDocs) >= maxCommitDocs {
		clear(m.commitDocs)
	}
	m.commitDocs[msg.hash] = msg.doc
	if m.scope.commit == "" || m.doc.at == m.scope.commit && m.doc.commit != nil {
		// The user went to different changes while git was busy.
		return nil
	}
	return m.showScope()
}

func (m *Model) loadCommit(c git.Commit) tea.Cmd {
	m.commitLoading = c.Hash
	ctx, repo, show := m.ctx, m.repo, m.display
	return func() tea.Msg {
		files, err := repo.CommitDiff(ctx, c)
		if err != nil {
			return commitMsg{hash: c.Hash, err: err}
		}
		d := newDocument(files, repo.Parent(c), c.Hash, &c)
		d.at = c.Hash
		d.prepare(ctx, repo, show)
		return commitMsg{hash: c.Hash, doc: d}
	}
}

func (m *Model) setDocument(d *document) {
	old := m.doc
	var where position
	if old != nil && m.rows != nil {
		where = m.position()
	}
	d.arrange(m.display.hideSpace)
	if old != nil && old != d {
		// Keep the colors of files that did not change.
		known := map[string]*docFile{}
		for _, f := range old.files {
			if f.spans != nil {
				known[f.fingerprint] = f
			}
		}
		for _, f := range d.files {
			if k := known[f.fingerprint]; k != nil && f.spans == nil && sameLines(k, f) {
				f.spans, f.highlightAsked = k.spans, true
			}
		}
	}
	m.keepOpen(old, d)
	m.doc = d
	m.findMatches()
	m.build()
	m.restore(where)
	m.buildPreview()
	if id := m.pendingNote; id != "" {
		m.pendingNote = ""
		m.showNote(id)
	}
}

// keepOpen keeps the open files open when their changes are different after a
// load. Without this, a large or generated file folds while the user reads it.
func (m *Model) keepOpen(old, d *document) {
	if old == nil || old == d || old.partial || old.whole != d.whole || old.since != d.since || old.commit != d.commit {
		return
	}
	for i, f := range old.files {
		at, ok := d.byPath[f.Path]
		if !ok || d.files[at].fingerprint == f.fingerprint {
			continue
		}
		folded, known := m.folded[f.fingerprint]
		if known && !folded || i == m.currentFile() && !m.isFolded(f) {
			m.folded[d.files[at].fingerprint] = false
		}
	}
}

// sameLines is true when two files with the same fingerprint show the same
// lines.
func sameLines(a, b *docFile) bool {
	// The fingerprint does not have the text of the opened lines.
	texts := len(a.opened)+len(b.opened) > 0 || a.hideSpace != b.hideSpace
	return slices.EqualFunc(a.Hunks, b.Hunks, func(a, b diff.Hunk) bool {
		return len(a.Lines) == len(b.Lines) &&
			(!texts || slices.EqualFunc(a.Lines, b.Lines, func(a, b diff.Line) bool { return a.Text == b.Text }))
	})
}

// rebuild makes the rows again after a change of the comments or the size, and
// keeps the cursor on the same item.
func (m *Model) rebuild() {
	if m.doc == nil {
		return
	}
	var where position
	if m.rows != nil {
		where = m.position()
	}
	m.build()
	m.restore(where)
	m.buildPreview()
}

func (m *Model) build() {
	m.viewed = make(map[string]bool, len(m.store.Data.Viewed))
	for _, f := range m.store.Data.Viewed {
		m.viewed[f] = true
	}
	m.rowWidth = m.layout().diff.w
	if m.draft != nil {
		m.sizeEditor()
	}
	comments := m.store.Data.Comments
	if m.doc.partial {
		// The lines of the comments are not known yet.
		comments = nil
	}
	m.rows = buildRows(m.doc, rowOptions{
		width:        m.rowWidth,
		comments:     comments,
		draft:        m.draft,
		editorRows:   m.editorRows(),
		hideResolved: m.hideResolved,
		scopeCommit:  m.doc.at,
		wholeBranch:  m.doc.whole,
		folded:       m.isFolded,
	})
}

func (m *Model) isFolded(f *docFile) bool {
	if v, ok := m.folded[f.fingerprint]; ok {
		return v
	}
	return m.isViewed(f) || f.Generated || f.added+f.removed > largeFile
}

func (m *Model) isViewed(f *docFile) bool {
	return m.viewed[f.fingerprint]
}

// askHighlight starts the coloring of the files that are on the screen or near
// it.
func (m *Model) askHighlight() tea.Cmd {
	if m.doc == nil || m.rows == nil {
		return nil
	}
	h := m.layout().diff.h
	var cmds []tea.Cmd
	for i := max(0, m.top-h); i < min(len(m.rows.rows), m.top+2*h); i++ {
		r := &m.rows.rows[i]
		if r.kind != rowLine {
			continue
		}
		f := m.doc.files[r.file]
		if f.highlightAsked {
			continue
		}
		f.highlightAsked = true
		ctx, repo, oldRev, newRev := m.ctx, m.repo, m.doc.oldRev, m.doc.newRev
		cmds = append(cmds, func() tea.Msg {
			var oldLines, newLines [][]highlight.Span
			if f.Status != diff.StatusAdded {
				if text, ok := repo.Content(ctx, oldRev, f.OldPath); ok {
					oldLines = highlight.Lines(f.OldPath, text)
				}
			}
			if f.Status != diff.StatusDeleted {
				if text, ok := repo.Content(ctx, newRev, f.Path); ok {
					newLines = highlight.Lines(f.Path, text)
				}
			}
			return highlightMsg{file: f, spans: f.lineColors(oldLines, newLines)}
		})
	}
	return tea.Batch(cmds...)
}

// change saves a change of the review and shows it.
func (m *Model) change(f func(*review.Data)) tea.Cmd {
	err := m.store.Update(f)
	m.rebuild()
	if err != nil {
		return m.fail(err)
	}
	return nil
}

func (m *Model) say(title, text string) tea.Cmd {
	return m.showToast(toast{title: title, text: text}, 4*time.Second)
}

func (m *Model) fail(err error) tea.Cmd {
	return m.showToast(toast{title: "Error", text: clean(err.Error()), isError: true}, 10*time.Second)
}

func (m *Model) showToast(t toast, d time.Duration) tea.Cmd {
	m.toastSerial++
	t.id = m.toastSerial
	m.toast = t
	return m.after(d, toastDoneMsg{t.id})
}

type pickerState struct {
	input textinput.Model
	// review is true when the user selects the branch to review, and false for
	// the base.
	review   bool
	branches []git.Branch
	cursor   int
}
