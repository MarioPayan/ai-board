package board

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// deckView is the open deck: the deck as last read, the answers being
// drafted (autosaved), the decision on screen and the note being edited.
type deckView struct {
	file     DeckFile
	state    DeckState
	cur      int  // the decision on screen, an index into the open items; len(open) is the review
	opt      int  // the focused option of the decision, -1 when none
	editing  int  // the item whose text box is open (len(open) is the general note), -1 when none
	editN    int  // the number of that item: a deck rewritten under the box can move or remove the position
	editGen  bool // the box is the general note
	editWhat editKind
	editKey  string // the option whose note is open, with editOptNote
	ta       textarea.Model
	confirm  bool         // the footer asks `N open: send anyway? y/n`
	status   string       // the footer's first line, until the next key
	thinking map[int]bool // items whose Suggest is running, by item number
	body     deckBody
	vp       viewport.Model // the page between the counter and the nav line
	split    bool           // the board body shows above the deck region
	navY     int            // the screen row of the nav line
	backW    int            // the widths of the Back and Next buttons on it
	nextW    int
}

// splitMin is the smallest body, in rows, that the deck shares with the
// board: below it the deck region takes the whole body.
const splitMin = 20

// editKind is what the open text box edits.
type editKind int

const (
	editNote    editKind = iota // the item note, or the general note
	editOther                   // the item's Other text
	editOptNote                 // the note on option editKey
)

// suggestMsg is a finished Suggest for item n of the deck id at round.
type suggestMsg struct {
	id     string
	round  int
	n      int
	option DeckOption
	err    error
}

// sendW is the width of the Send button at the start of the last line,
// ` Send ` reversed in color, `[Send]` without.
const sendW = 6

// copyText puts text on the clipboard: OSC 52 to the terminal and, when on
// PATH, wl-copy. Tests replace it.
var copyText = func(text string) {
	termenv.Copy(text)
	if p, err := exec.LookPath("wl-copy"); err == nil {
		c := exec.Command(p)
		c.Stdin = strings.NewReader(text)
		_ = c.Run()
	}
}

// openURL opens url in the browser without waiting. Tests replace it.
var openURL = func(url string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	c := exec.Command(name, url)
	if err := c.Start(); err != nil {
		return err
	}
	go func() { _ = c.Wait() }()
	return nil
}

// validDecks are the decks that parsed.
func validDecks(s *Snapshot) []DeckFile {
	var out []DeckFile
	for _, d := range s.Decks {
		if d.Err == nil {
			out = append(out, d)
		}
	}
	return out
}

func (m *model) openDeck(f DeckFile) tea.Cmd {
	ta := textarea.New()
	ta.ShowLineNumbers = false
	ta.SetHeight(3)
	ta.Placeholder = "Type a note…"
	ta.KeyMap.InsertNewline.SetKeys("alt+enter")
	vp := viewport.New(80, 10)
	vp.KeyMap.Left = key.NewBinding(key.WithDisabled())
	vp.KeyMap.Right = key.NewBinding(key.WithDisabled())
	m.dv = &deckView{file: f, state: LoadDraft(m.draftPath(f)), opt: -1, editing: -1, ta: ta, thinking: map[int]bool{}, vp: vp}
	m.picking = false
	m.vp.GotoTop()
	m.layout()
	return tea.EnableMouseCellMotion
}

func (m *model) closeDeck() tea.Cmd {
	m.dv, m.picking = nil, false
	m.vp.GotoTop()
	m.layout()
	return tea.DisableMouse
}

func (m *model) draftPath(f DeckFile) string {
	return AnswerBase(m.dir, f.Deck.ID, f.Deck.Round) + ".draft.json"
}

// pressD opens the deck view: the only deck directly, a picker when there
// are several, nothing when there is none.
func (m *model) pressD() tea.Cmd {
	decks := validDecks(m.snap)
	switch len(decks) {
	case 0:
		return nil
	case 1:
		return m.openDeck(decks[0])
	}
	m.picking, m.pickSel = true, 0
	for i, d := range decks { // start on the first deck still waiting for answers
		if !d.Sent {
			m.pickSel = i
			break
		}
	}
	m.vp.GotoTop()
	m.layout()
	return tea.EnableMouseCellMotion
}

// DecisionIcon marks a deck waiting for answers: in the header row, the
// deck counter and the terminal title, so it is found at a glance.
const DecisionIcon = "🙋"

func roundKey(f DeckFile) string { return fmt.Sprintf("%s-r%d", f.Deck.ID, f.Deck.Round) }

// unsent are the parsed decks whose round has no answers file.
func unsent(s *Snapshot) []DeckFile {
	var out []DeckFile
	for _, d := range validDecks(s) {
		if !d.Sent {
			out = append(out, d)
		}
	}
	return out
}

// dismiss remembers every round waiting now as closed by hand, so syncDeck
// leaves the board on screen until a new deck or round arrives.
func (m *model) dismiss() {
	if m.dismissed == nil {
		m.dismissed = map[string]bool{}
	}
	for _, d := range unsent(m.snap) {
		m.dismissed[roundKey(d)] = true
	}
}

// windowTitle is the terminal title: `board: <name>`, prefixed `🙋 ` while
// a deck's round has no answers file, else `📥 ` while a pending item
// exists.
func windowTitle(s *Snapshot, name string) string {
	switch {
	case len(unsent(s)) > 0:
		return DecisionIcon + " board: " + name
	case len(s.Board.Pending) > 0:
		return "📥 board: " + name
	}
	return "board: " + name
}

// syncDeck keeps the deck view open while a deck waits for answers: it opens
// the first one not closed by hand, moves on when the open one is sent or
// removed, closes when none is left, and keeps the terminal title marked.
func (m *model) syncDeck() tea.Cmd {
	waiting := unsent(m.snap)
	var cmds []tea.Cmd
	title := windowTitle(m.snap, m.name)
	if title != m.title {
		m.title = title
		cmds = append(cmds, tea.SetWindowTitle(title))
	}
	if m.dv != nil {
		for _, d := range waiting {
			if d.Name == m.dv.file.Name {
				return tea.Batch(cmds...)
			}
		}
	}
	var next *DeckFile
	for i, d := range waiting {
		if !m.dismissed[roundKey(d)] {
			next = &waiting[i]
			break
		}
	}
	switch {
	case next != nil && !m.picking:
		cmds = append(cmds, m.openDeck(*next))
	case m.dv != nil:
		cmds = append(cmds, m.closeDeck())
	}
	return tea.Batch(cmds...)
}

// refreshDeck takes the reloaded deck file into the open view. A new round
// starts from that round's draft.
func (m *model) refreshDeck() {
	if m.dv == nil {
		return
	}
	for _, d := range m.snap.Decks {
		if d.Name != m.dv.file.Name || d.Err != nil {
			continue
		}
		if d.Deck.ID != m.dv.file.Deck.ID || d.Deck.Round != m.dv.file.Deck.Round {
			m.dv.state = d.State
			m.dv.status = fmt.Sprintf("round %d", d.Deck.Round)
		}
		m.dv.file = d
		if c := min(m.dv.cur, len(d.Deck.OpenItems())); c != m.dv.cur {
			m.dv.cur, m.dv.opt = c, -1
		}
		if m.dv.editing >= 0 { // the open box follows its item, not its position
			m.dv.editing = len(d.Deck.OpenItems())
			if i, _, ok := m.dv.editItem(); ok {
				m.dv.editing = i
				m.dv.setCur(i)
			}
		}
		return
	}
}

func (dv *deckView) open() []DeckItem { return dv.file.Deck.OpenItems() }

// editItem is the open item the text box was opened on and its position,
// found by number; false for the general note and for an item a rewrite
// removed or decided.
func (dv *deckView) editItem() (int, DeckItem, bool) {
	if !dv.editGen {
		for i, it := range dv.open() {
			if it.N == dv.editN {
				return i, it, true
			}
		}
	}
	return 0, DeckItem{}, false
}

// footLines is the height of the deck footer: two lines, six while a note
// is open.
func (dv *deckView) footLines() int {
	if dv.editing >= 0 {
		return 6
	}
	return 2
}

// deckLayout sizes the deck view. The body under the fixed area holds the
// board (m.vp, a third of it) above a rule and the deck region, or, when
// the body is shorter than splitMin, only the deck region: the counter
// line, the page (dv.vp) and the nav line. An open text box takes its rows
// from the page, so the split does not change while typing.
func (m *model) deckLayout(board string) {
	dv := m.dv
	dv.body = m.r.renderDeck(dv.file, dv.state, deckFocus{item: dv.cur, opt: dv.opt, thinking: dv.thinking}, m.w)
	top := lipgloss.Height(m.top)
	h := m.h - top - 2
	dv.split = h >= splitMin
	region, regionY := h, top
	if dv.split {
		m.vp.Height = h / 3
		m.vp.SetContent(board)
		region, regionY = h-m.vp.Height-1, top+m.vp.Height+1
	}
	dv.vp.Width = m.w
	dv.vp.Height = max(1, region-2-(dv.footLines()-2))
	dv.vp.SetContent(strings.Join(dv.body.lines, "\n"))
	dv.navY = regionY + 1 + dv.vp.Height
	_, dv.backW, dv.nextW = m.r.deckNav(dv.cur, len(dv.open()), m.w)
	dv.ta.SetWidth(max(10, m.w-2))
}

// deckRegion is the deck view below the fixed area: the board and a rule
// when split, the counter, the page, the nav line and the footer.
func (m *model) deckRegion() string {
	dv := m.dv
	var b strings.Builder
	if dv.split {
		b.WriteString(m.vp.View() + "\n" + m.r.st.rule.Render(strings.Repeat("─", m.w)) + "\n")
	}
	nav, _, _ := m.r.deckNav(dv.cur, len(dv.open()), m.w)
	b.WriteString(m.r.deckCounter(dv.file, dv.state, dv.cur, m.w) + "\n" + dv.vp.View() + "\n" + nav + "\n" + m.deckFooter())
	return b.String()
}

// saveDraft writes the draft and hands it to the snapshot, so the header
// slot counts the picks before the watcher reloads.
func (m *model) saveDraft() {
	if err := SaveDraft(m.draftPath(m.dv.file), m.dv.state); err != nil {
		m.dv.status = m.r.st.err.Render("draft not saved: " + err.Error())
	}
	for i := range m.snap.Decks {
		if m.snap.Decks[i].Name == m.dv.file.Name {
			m.snap.Decks[i].State = m.dv.state.clone()
		}
	}
}

// goPage shows decision i (len(open) is the review) from its top.
func (m *model) goPage(i int) {
	dv := m.dv
	if c := max(0, min(i, len(dv.open()))); c != dv.cur {
		dv.cur, dv.opt = c, -1
		dv.vp.GotoTop()
	}
	m.layout()
}

// next goes to the next decision, from the last one to the review, and
// on the review sends.
func (m *model) next() {
	if m.dv.cur >= len(m.dv.open()) {
		m.trySend()
		return
	}
	m.goPage(m.dv.cur + 1)
}

// setCur focuses open item i, keeping the option focus only when the item
// does not change.
func (dv *deckView) setCur(i int) {
	if i != dv.cur {
		dv.cur, dv.opt = i, -1
	}
}

// pick sets option j of open item i, or clears it when it is the pick.
func (m *model) pick(i, j int) {
	open := m.dv.open()
	if i >= len(open) {
		return
	}
	opts := OptionsFor(open[i], m.dv.state)
	if j < 0 || j >= len(opts) {
		return
	}
	n, key := open[i].N, opts[j].Key
	if m.dv.state.Choices[n] == key {
		delete(m.dv.state.Choices, n)
	} else {
		m.dv.state.Choices[n] = key
	}
	m.dv.setCur(i)
	m.saveDraft()
	m.layout()
}

// pickOther answers open item i with Other and opens its text box.
func (m *model) pickOther(i int) tea.Cmd {
	dv := m.dv
	if i >= len(dv.open()) {
		return nil
	}
	dv.state.Choices[dv.open()[i].N] = otherKey
	m.saveDraft()
	return m.editText(i, editOther, "")
}

// moveOpt moves the option focus of the decision on screen by delta.
func (m *model) moveOpt(delta int) {
	dv := m.dv
	open := dv.open()
	if dv.cur >= len(open) {
		return
	}
	n := len(OptionsFor(open[dv.cur], dv.state))
	switch {
	case n == 0:
		return
	case dv.opt < 0 && delta < 0:
		dv.opt = n - 1
	default:
		dv.opt = max(0, min(n-1, dv.opt+delta))
	}
	m.layout()
}

// editOptNote opens the note on option j of open item i: the focused
// option, else the picked one, else the first.
func (m *model) editOptNote(i, j int) tea.Cmd {
	dv := m.dv
	open := dv.open()
	if i >= len(open) {
		return nil
	}
	opts := OptionsFor(open[i], dv.state)
	if j < 0 {
		j = 0
		for k, o := range opts {
			if o.Key == dv.state.Choices[open[i].N] {
				j = k
			}
		}
	}
	if j >= len(opts) {
		return nil
	}
	dv.setCur(i)
	dv.opt = j
	return m.editText(i, editOptNote, opts[j].Key)
}

func (m *model) editNote(i int) tea.Cmd { return m.editText(i, editNote, "") }

// editText opens the text box on item i's note, Other text or the note on
// option key (len(open) is the general note).
func (m *model) editText(i int, what editKind, key string) tea.Cmd {
	dv := m.dv
	dv.setCur(i)
	dv.editing, dv.editWhat, dv.editKey = i, what, key
	open := dv.open()
	if dv.editGen = i >= len(open); !dv.editGen {
		dv.editN = open[i].N
	}
	switch {
	case i >= len(open):
		dv.ta.SetValue(dv.state.General)
	case what == editOther:
		dv.ta.SetValue(dv.state.Other[open[i].N])
	case what == editOptNote:
		dv.ta.SetValue(dv.state.OptNotes[open[i].N][key])
	default:
		dv.ta.SetValue(dv.state.Notes[open[i].N])
	}
	dv.ta.CursorEnd()
	m.layout()
	return dv.ta.Focus()
}

func (m *model) saveNote() {
	dv := m.dv
	v := strings.TrimSpace(dv.ta.Value())
	n := dv.editN
	switch {
	case dv.editGen:
		dv.state.General = v
	case dv.editWhat == editOther:
		dv.state.setOther(n, v)
	case dv.editWhat == editOptNote:
		dv.state.setOptNote(n, dv.editKey, v)
	case v == "":
		delete(dv.state.Notes, n)
	default:
		dv.state.Notes[n] = v
	}
	if _, _, ok := dv.editItem(); !ok && !dv.editGen && v != "" {
		// never another item's note: it stays under its own number, unsent
		dv.status = m.r.st.noteWaiting.Render(fmt.Sprintf("item %d is no longer open: text kept in the draft, not sent", n))
	}
	m.saveDraft()
}

// suggest asks Claude, off the UI goroutine, for one new option for open
// item i. The answer arrives as a suggestMsg.
func (m *model) suggest(i int) tea.Cmd {
	dv := m.dv
	open := dv.open()
	if i >= len(open) || dv.thinking[open[i].N] {
		return nil
	}
	it, d := open[i], dv.file.Deck
	dv.setCur(i)
	dv.thinking[it.N] = true
	dv.status = m.r.st.dim.Render("Thinking…")
	m.layout()
	prompt := suggestPrompt(&d, it, dv.state)
	return func() tea.Msg {
		o, err := suggestOption(context.Background(), prompt)
		return suggestMsg{id: d.ID, round: d.Round, n: it.N, option: o, err: err}
	}
}

// applySuggestion adds a generated option to its item under the next key,
// in the open view when it shows that deck and round, else in the draft
// file of that round.
func (m *model) applySuggestion(msg suggestMsg) {
	dv := m.dv
	here := dv != nil && dv.file.Deck.ID == msg.id && dv.file.Deck.Round == msg.round
	if here {
		delete(dv.thinking, msg.n)
	}
	var it DeckItem
	var f *DeckFile
	for i := range m.snap.Decks {
		d := &m.snap.Decks[i]
		if d.Err == nil && d.Deck.ID == msg.id && d.Deck.Round == msg.round {
			f = d
			for _, x := range d.Deck.OpenItems() {
				if x.N == msg.n {
					it = x
				}
			}
		}
	}
	if f == nil || it.N == 0 {
		return // the deck or the round is gone
	}
	if msg.err != nil {
		if here {
			dv.status = m.r.st.err.Render(suggestFailText(msg.err))
		}
		return
	}
	if here {
		msg.option.Key = NextKey(it, dv.state)
		dv.state.addExtra(it.N, msg.option)
		m.saveDraft()
		dv.status = m.r.st.ok.Render(fmt.Sprintf("✓ %d%s generated: %s", it.N, msg.option.Key, msg.option.Title))
		return
	}
	path := AnswerBase(m.dir, msg.id, msg.round) + ".draft.json"
	s := LoadDraft(path)
	msg.option.Key = NextKey(it, s)
	s.addExtra(it.N, msg.option)
	if SaveDraft(path, s) == nil {
		f.State = s
	}
}

// send writes the answers file, copies the text and says so in the footer.
func (m *model) send() {
	dv := m.dv
	text, err := SendAnswers(m.dir, &dv.file.Deck, dv.state)
	if err != nil {
		dv.status = m.r.st.err.Render("send failed: " + err.Error())
		return
	}
	copyText(text)
	done, total := dv.file.Deck.Answered(dv.state)
	dv.status = m.r.st.ok.Render(fmt.Sprintf("✓ sent %d/%d · copied", done, total))
	m.reload()
	m.refreshDeck()
	m.layout()
}

// trySend sends, or asks first when items are still open.
func (m *model) trySend() {
	if done, total := m.dv.file.Deck.Answered(m.dv.state); done < total {
		m.dv.confirm = true
		return
	}
	m.send()
}

// nextOpen goes to the next decision without a pick after this one.
func (m *model) nextOpen() {
	open := m.dv.open()
	for k := 1; k <= len(open); k++ {
		i := (m.dv.cur + k) % len(open)
		if !picked(open[i], m.dv.state) {
			m.goPage(i)
			return
		}
	}
	m.dv.status = m.r.st.dim.Render("every item has a pick")
}

func (m *model) openFocusedURL() {
	dv := m.dv
	u := dv.file.Deck.URL
	if open := dv.open(); dv.cur < len(open) && open[dv.cur].URL != "" {
		u = open[dv.cur].URL
	}
	if u == "" {
		dv.status = m.r.st.dim.Render("no url for this item or deck")
		return
	}
	if err := openURL(u); err != nil {
		dv.status = m.r.st.err.Render("open failed: " + err.Error())
		return
	}
	dv.status = m.r.st.dim.Render("opened " + u)
}

// pickKey maps a-d and 1-9 to an option index, and on a confirm item y, r
// and f to Approve, Reject and Defer.
func pickKey(k string, it DeckItem) (int, bool) {
	if len(k) != 1 {
		return 0, false
	}
	c := k[0]
	switch {
	case c >= 'a' && c <= 'd':
		return int(c - 'a'), true
	case c >= '1' && c <= '9':
		return int(c - '1'), true
	}
	if it.Kind == "confirm" {
		for key, alias := range confirmAlias {
			if alias == k {
				return int(key[0] - 'A'), true
			}
		}
	}
	return 0, false
}

func (m *model) deckKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	dv := m.dv
	if dv.editing >= 0 {
		switch msg.String() {
		case "enter":
			m.saveNote()
			fallthrough
		case "esc":
			dv.editing = -1
			dv.ta.Blur()
			m.layout()
			return m, nil
		}
		var cmd tea.Cmd
		dv.ta, cmd = dv.ta.Update(msg)
		return m, cmd
	}
	if dv.confirm {
		dv.confirm = false
		if msg.String() == "y" {
			m.send()
		}
		return m, nil
	}
	dv.status = ""
	open := dv.open()
	k := msg.String()
	switch k {
	case "ctrl+c", "q":
		return m, tea.Quit
	case "esc", "D":
		m.dismiss()
		return m, m.closeDeck()
	case "enter", "tab":
		m.next()
	case "backspace", "shift+tab":
		m.goPage(dv.cur - 1)
	case "j", "down":
		dv.vp.ScrollDown(1)
	case "k", "up":
		dv.vp.ScrollUp(1)
	case "pgdown":
		dv.vp.PageDown()
	case "pgup":
		dv.vp.PageUp()
	case "x":
		if dv.cur < len(open) {
			delete(dv.state.Choices, open[dv.cur].N)
			m.saveDraft()
			m.layout()
		}
	case "n":
		return m, m.editNote(dv.cur)
	case "e":
		return m, m.editOptNote(dv.cur, dv.opt)
	case "O":
		return m, m.pickOther(dv.cur)
	case "g":
		return m, m.suggest(dv.cur)
	case "left":
		m.moveOpt(-1)
	case "right":
		m.moveOpt(1)
	case "N":
		return m, m.editNote(len(open))
	case "R":
		n := dv.file.Deck.FillRecommended(dv.state)
		m.saveDraft()
		dv.status = m.r.st.dim.Render(fmt.Sprintf("%d filled with the recommendation", n))
		m.layout()
	case "u":
		m.nextOpen()
	case "o":
		m.openFocusedURL()
	case "s":
		m.trySend()
	default:
		if dv.cur < len(open) {
			if j, ok := pickKey(k, open[dv.cur]); ok {
				m.pick(dv.cur, j)
			}
		}
	}
	return m, nil
}

func (m *model) deckMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	dv := m.dv
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		var cmd tea.Cmd
		if dv.split && msg.Y < lipgloss.Height(m.top)+m.vp.Height { // the wheel over the board
			m.vp, cmd = m.vp.Update(msg)
		} else {
			dv.vp, cmd = dv.vp.Update(msg)
		}
		return m, cmd
	}
	if dv.editing >= 0 {
		return m, nil
	}
	if dv.confirm {
		dv.confirm = false
	}
	if msg.Y == m.h-1 && msg.X < sendW {
		m.trySend()
		return m, nil
	}
	if msg.Y == dv.navY {
		switch {
		case msg.X < dv.backW:
			dv.status = ""
			m.goPage(dv.cur - 1)
		case msg.X >= m.w-dv.nextW:
			dv.status = ""
			m.next()
		}
		return m, nil
	}
	y := msg.Y - (dv.navY - dv.vp.Height)
	if y < 0 || y >= dv.vp.Height {
		return m, nil
	}
	line := dv.vp.YOffset + y
	t, ok := dv.body.targets[line]
	if !ok {
		return m, nil
	}
	dv.status = ""
	if x, ok := dv.body.noteX[line]; ok && msg.X >= x && msg.X < x+len(addNote) {
		t.note = true
	}
	switch {
	case t.note:
		return m, m.editOptNote(t.item, t.opt)
	case t.opt == tgtHeader:
	case t.opt == tgtGo:
		m.goPage(t.item)
	case t.opt == tgtNote:
		return m, m.editNote(t.item)
	case t.opt == tgtOther:
		return m, m.pickOther(t.item)
	case t.opt == tgtSuggest:
		return m, m.suggest(t.item)
	case t.opt == tgtURL:
		dv.setCur(t.item)
		m.openFocusedURL()
		m.layout()
	default:
		m.pick(t.item, t.opt)
		dv.opt = t.opt
		m.layout()
	}
	return m, nil
}

// deckKeys follows the Send button; with it the line fits 80 columns
// (TestDeckFooterFits80). The help lists every deck key.
const deckKeys = "  ⏎ next ⌫ back  j/k scroll  a-d pick  O other  n N note  R rec  esc"

// deckFooter is two lines: the status (or the send prompt), then the Send
// button and the keys; six while a note is open: a rule, the note's name,
// the text box and its keys.
func (m *model) deckFooter() string {
	dv := m.dv
	st := m.r.st
	if dv.editing >= 0 {
		name := "General notes"
		if _, it, ok := dv.editItem(); !ok && !dv.editGen {
			name = fmt.Sprintf("Item %d is no longer open", dv.editN)
		} else if ok {
			switch dv.editWhat {
			case editOther:
				name = fmt.Sprintf("Other for %d. %s", it.N, it.Title)
			case editOptNote:
				o, _ := optionFor(it, dv.state, dv.editKey)
				name = fmt.Sprintf("Note on %d%s. %s", it.N, o.Key, o.Title)
			default:
				name = fmt.Sprintf("Note on %d. %s", it.N, it.Title)
			}
		}
		return st.rule.Render(strings.Repeat("─", m.w)) + "\n" + st.bold.Render(trunc(name, m.w)) + "\n" +
			dv.ta.View() + "\n" + st.dim.Render(trunc("enter save · alt+enter newline · esc cancel", m.w))
	}
	done, total := dv.file.Deck.Answered(dv.state)
	status := dv.status
	switch {
	case dv.confirm:
		status = st.noteWaiting.Render(fmt.Sprintf("%d open: send anyway? y/n", total-done))
	case status == "" && dv.cur >= len(dv.open()):
		status = st.dim.Render("click a row to answer it again, ⏎ sends")
	case status == "":
		status = st.dim.Render("click an option to pick it, ✎ to write a note")
	}
	send := " Send "
	if m.r.Color {
		send = st.bold.Reverse(true).Render(send)
	} else {
		send = "[Send]"
	}
	return trunc(status, m.w) + "\n" + trunc(send+st.dim.Render(deckKeys), m.w)
}

func (m *model) pickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	decks := validDecks(m.snap)
	switch msg.String() {
	case "ctrl+c", "q":
		return m, tea.Quit
	case "esc", "D":
		m.dismiss()
		return m, m.closeDeck()
	case "j", "down", "tab":
		m.pickSel = min(m.pickSel+1, len(decks)-1)
	case "k", "up", "shift+tab":
		m.pickSel = max(m.pickSel-1, 0)
	case "enter":
		if m.pickSel < len(decks) {
			return m, m.openDeck(decks[m.pickSel])
		}
	}
	m.layout()
	return m, nil
}

func (m *model) pickerMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return m, nil
	}
	decks := validDecks(m.snap)
	// row 0 is the heading; deck i is on row i+1
	if i := msg.Y - lipgloss.Height(m.top) + m.vp.YOffset - 1; i >= 0 && i < len(decks) {
		return m, m.openDeck(decks[i])
	}
	return m, nil
}
