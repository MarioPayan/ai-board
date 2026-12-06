package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
)

// The panel deck of testdata/decisions, as the answers file names it.
const (
	panelHead = "DECISIONS · panel · round 1\n# Panel build choices\n\n"
	skip1     = "1 skipped — Where deck files live"
	skip2     = "2 skipped — Ship the R key"
	skip3     = "3 skipped — Note editor"
)

// freshDeck is the deck view on the panel deck with no draft: nothing
// picked, no notes.
func freshDeck(t *testing.T) (*model, *[]string) {
	t.Helper()
	m, copied := deckModel(t)
	if err := os.Remove(AnswerBase(m.dir, "panel", 1) + ".draft.json"); err != nil {
		t.Fatal(err)
	}
	m.reload()
	m.openDeck(m.snap.Decks[0])
	return m, copied
}

// typeBox fills the open text box and saves it.
func typeBox(m *model, text string) {
	m.dv.ta.SetValue(text)
	deckPress(m, "enter")
}

// sendDeck presses s and confirms when the view asks first.
func sendDeck(m *model) {
	deckPress(m, "s")
	if m.dv.confirm {
		deckPress(m, "y")
	}
}

// panelAnswers is the answers file of the panel deck's round 1, without its
// two header lines.
func panelAnswers(t *testing.T, m *model) string {
	t.Helper()
	b, err := os.ReadFile(AnswerBase(m.dir, "panel", 1) + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	body, ok := strings.CutPrefix(string(b), panelHead)
	if !ok {
		t.Fatalf("answers file does not start with %q:\n%s", panelHead, b)
	}
	return body
}

// What Send writes for each way of answering, key by key: the line an agent
// reads must name the option the keys picked, and nothing they did not.
func TestSendWritesWhatTheKeysPicked(t *testing.T) {
	const optA = "1A — Where deck files live: decisions/ in the board dir (recommended)"
	rest := "\n" + skip2 + "\n" + skip3
	cases := []struct {
		name string
		do   func(m *model)
		want string
	}{
		{"nothing picked", func(m *model) {}, skip1 + rest},
		{"a letter picks", func(m *model) { deckPress(m, "a") }, optA + rest},
		{"a number picks like a letter, and only the recommended option is flagged", func(m *model) { deckPress(m, "2") },
			"1B — Where deck files live: Anywhere, path in board.json" + rest},
		{"a later pick replaces the earlier one", func(m *model) { deckPress(m, "a", "b") },
			"1B — Where deck files live: Anywhere, path in board.json" + rest},
		{"the picked key again clears it", func(m *model) { deckPress(m, "a", "a") }, skip1 + rest},
		{"x clears", func(m *model) { deckPress(m, "b", "x") }, skip1 + rest},
		{"a key past the last option picks nothing", func(m *model) { deckPress(m, "d", "9") }, skip1 + rest},
		{"a key past the last option keeps the pick", func(m *model) { deckPress(m, "a", "c") }, optA + rest},
		{"y, r and f answer nothing on a choice item", func(m *model) { deckPress(m, "y", "r", "f") }, skip1 + rest},
		{"y approves a confirm item", func(m *model) { deckPress(m, "tab", "y") },
			skip1 + "\n2A — Ship the R key: Approve\n" + skip3},
		{"r rejects", func(m *model) { deckPress(m, "tab", "r") },
			skip1 + "\n2B — Ship the R key: Reject\n" + skip3},
		{"f defers", func(m *model) { deckPress(m, "tab", "f") },
			skip1 + "\n2C — Ship the R key: Defer\n" + skip3},
		{"c and 3 are Defer too", func(m *model) { deckPress(m, "tab", "c", "3", "c") },
			skip1 + "\n2C — Ship the R key: Defer\n" + skip3},
		{"Other with its text, trimmed", func(m *model) { deckPress(m, "O"); typeBox(m, "  ship both \n") },
			"1 Other — Where deck files live: \"ship both\"" + rest},
		{"Other left empty", func(m *model) { deckPress(m, "O", "esc") },
			"1 Other — Where deck files live: \"\"" + rest},
		{"an option picked after Other sends the option, not the Other text", func(m *model) {
			deckPress(m, "O")
			typeBox(m, "ship both")
			deckPress(m, "a")
		}, optA + rest},
		{"x after Other is a skipped item", func(m *model) {
			deckPress(m, "O")
			typeBox(m, "ship both")
			deckPress(m, "x")
		}, skip1 + rest},
		{"a note on an item left open", func(m *model) { deckPress(m, "n"); typeBox(m, " why\nnot ") },
			skip1 + "\n   note: why\n      not" + rest},
		{"a note saved empty is removed", func(m *model) {
			deckPress(m, "n")
			typeBox(m, "why")
			deckPress(m, "n")
			typeBox(m, "  ")
		}, skip1 + rest},
		{"a note on an option that is not the pick", func(m *model) {
			deckPress(m, "a", "right", "right", "e")
			typeBox(m, "maybe later")
		}, optA + "\n   note on B: maybe later" + rest},
		{"a cancelled text box changes nothing", func(m *model) {
			deckPress(m, "n")
			m.dv.ta.SetValue("never saved")
			deckPress(m, "esc")
		}, skip1 + rest},
		{"the general note, from any page", func(m *model) { deckPress(m, "tab", "N"); typeBox(m, "one\ntwo") },
			skip1 + rest + "\n\nGeneral notes:\n   one\n   two"},
		{"R answers only the items with a recommendation", func(m *model) { deckPress(m, "R") },
			optA + "\n" + skip2 + "\n3A — Note editor: Inline text box (recommended)"},
		{"R keeps a pick", func(m *model) { deckPress(m, "b", "R") },
			"1B — Where deck files live: Anywhere, path in board.json\n" + skip2 + "\n3A — Note editor: Inline text box (recommended)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, copied := freshDeck(t)
			c.do(m)
			sendDeck(m)
			if got := panelAnswers(t, m); got != c.want {
				t.Errorf("answers:\n%s\n--- want\n%s", got, c.want)
			}
			if len(*copied) != 1 || (*copied)[0] != panelHead+c.want {
				t.Errorf("the clipboard should carry the same text once: %q", *copied)
			}
			ents, _ := os.ReadDir(filepath.Join(m.dir, "answers"))
			for _, e := range ents {
				if strings.HasPrefix(e.Name(), ".") {
					t.Errorf("temp file left in answers/: %s", e.Name())
				}
			}
		})
	}
}

// The text of an Other answer stays in the draft when the pick is cleared,
// and O brings it back, as the web deck does.
func TestOtherTextKeptWhenCleared(t *testing.T) {
	m, _ := freshDeck(t)
	deckPress(m, "O")
	typeBox(m, "ship both")
	deckPress(m, "x")
	d := LoadDraft(m.draftPath(m.dv.file))
	if _, ok := d.Choices[1]; ok || d.Other[1] != "ship both" {
		t.Fatalf("x should clear the pick and keep the text in the draft: %#v", d)
	}
	deckPress(m, "O")
	if m.dv.ta.Value() != "ship both" {
		t.Errorf("O should reopen the box on the kept text, got %q", m.dv.ta.Value())
	}
	deckPress(m, "esc")
	sendDeck(m)
	if want := "1 Other — Where deck files live: \"ship both\"\n" + skip2 + "\n" + skip3; panelAnswers(t, m) != want {
		t.Errorf("answers:\n%s\n--- want\n%s", panelAnswers(t, m), want)
	}
}

// A pick in the draft that names an option the deck no longer has (the deck
// was rewritten, a generated option is gone) is an open item again: it is
// sent as skipped and Send asks first, never as some other option.
func TestStalePickIsSkipped(t *testing.T) {
	m, _ := deckModel(t)
	write(t, AnswerBase(m.dir, "panel", 1)+".draft.json", `{"choices": {"1": "C", "2": "D", "3": "C"}, "notes": {}}`)
	m.reload()
	m.openDeck(m.snap.Decks[0])
	if done, total := m.dv.file.Deck.Answered(m.dv.state); done != 0 || total != 3 {
		t.Errorf("Answered = %d/%d, want 0/3", done, total)
	}
	deckPress(m, "s")
	if !m.dv.confirm {
		t.Fatal("Send should ask first: no item has a pick the deck knows")
	}
	deckPress(m, "y")
	if got, want := panelAnswers(t, m), skip1+"\n"+skip2+"\n"+skip3; got != want {
		t.Errorf("answers:\n%s\n--- want\n%s", got, want)
	}
}

// Every change is on disk before the next key: a viewer started again on
// the same directory shows the same answers and sends the same text.
func TestDraftSurvivesQuit(t *testing.T) {
	m, _ := freshDeck(t)
	path := m.draftPath(m.dv.file)
	onDisk := func(what string) DeckState {
		t.Helper()
		d := LoadDraft(path)
		if !reflect.DeepEqual(d, m.dv.state) {
			t.Fatalf("after %s the draft on disk is %#v, the view has %#v", what, d, m.dv.state)
		}
		return d
	}
	deckPress(m, "b")
	onDisk("a pick")
	deckPress(m, "tab", "O")
	typeBox(m, "after the demo")
	onDisk("Other")
	deckPress(m, "tab", "n")
	typeBox(m, "short notes\nonly")
	onDisk("an item note")
	deckPress(m, "right", "e")
	typeBox(m, "the one I use")
	onDisk("a note on an option")
	deckPress(m, "N")
	typeBox(m, "thanks")
	want := onDisk("the general note")
	if _, err := os.Stat(AnswerBase(m.dir, "panel", 1) + ".txt"); err == nil {
		t.Fatal("drafting must not write the answers file")
	}

	// "quit" and start again: a new viewer on the same directory
	m2 := &model{dir: m.dir, r: &Renderer{}, snap: Load(m.dir), vp: viewport.New(80, 10)}
	m2.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	if !reflect.DeepEqual(m2.snap.Decks[0].State, want) {
		t.Errorf("the board counts the deck from another draft: %#v", m2.snap.Decks[0].State)
	}
	m2.syncDeck() // the waiting deck opens by itself
	if m2.dv == nil || !reflect.DeepEqual(m2.dv.state, want) {
		t.Fatalf("the restarted viewer did not restore the draft %#v", want)
	}
	sendDeck(m2)
	wantText := "1B — Where deck files live: Anywhere, path in board.json\n" +
		"2 Other — Ship the R key: \"after the demo\"\n" +
		skip3 + "\n   note: short notes\n      only\n   note on A: the one I use\n\n" +
		"General notes:\n   thanks"
	if got := panelAnswers(t, m2); got != wantText {
		t.Errorf("answers after the restart:\n%s\n--- want\n%s", got, wantText)
	}
}

// A draft that does not parse is an empty one, and the view works on it:
// the next pick replaces the broken file with a good draft.
func TestBrokenDraftIsEmpty(t *testing.T) {
	for _, c := range []struct{ name, draft string }{
		{"empty file", ""},
		{"cut short", `{"choices": {"1": "B"}, "notes": {"1": "half a no`},
		{"not an object", `["1A"]`},
		{"null", `null`},
		{"null maps", `{"choices": null, "notes": null, "other": null, "optNotes": null, "extra": null}`},
		{"text", `1A please`},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, _ := deckModel(t)
			path := AnswerBase(m.dir, "panel", 1) + ".draft.json"
			write(t, path, c.draft)
			m.reload()
			m.openDeck(m.snap.Decks[0])
			if done, total := m.dv.file.Deck.Answered(m.dv.state); done != 0 || total != 3 {
				t.Fatalf("a broken draft answers %d/%d, want 0/3: %#v", done, total, m.dv.state)
			}
			deckPress(m, "b", "n")
			typeBox(m, "typed after the broken draft")
			deckPress(m, "O", "esc", "right", "e")
			typeBox(m, "on A")
			d := LoadDraft(path)
			if d.Choices[1] != "other" || d.Notes[1] != "typed after the broken draft" || d.OptNotes[1]["A"] != "on A" {
				t.Errorf("the draft was not replaced by a good one: %#v", d)
			}
		})
	}
}

func rewriteDeck(t *testing.T, m *model, change func(d *Deck)) {
	t.Helper()
	p := filepath.Join(m.dir, "decisions", "panel.json")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var d Deck
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	change(&d)
	if b, err = json.Marshal(d); err != nil {
		t.Fatal(err)
	}
	write(t, p, string(b))
	m.Update(fileMsg{}) // what the watcher sends
}

// A new round written while the deck is open starts clean: the picks of the
// round before are not sent as answers to the new questions.
func TestNewRoundWhileOpenStartsClean(t *testing.T) {
	m, _ := freshDeck(t)
	deckPress(m, "b", "n")
	typeBox(m, "round one note")
	rewriteDeck(t, m, func(d *Deck) { d.Round = 2 })
	if m.dv == nil || m.dv.file.Deck.Round != 2 {
		t.Fatal("the open view should follow the deck to round 2")
	}
	if len(m.dv.state.Choices) != 0 || len(m.dv.state.Notes) != 0 {
		t.Fatalf("round 2 starts with round 1's answers: %#v", m.dv.state)
	}
	sendDeck(m)
	b, err := os.ReadFile(AnswerBase(m.dir, "panel", 2) + ".txt")
	if want := "DECISIONS · panel · round 2\n# Panel build choices\n\n" + skip1 + "\n" + skip2 + "\n" + skip3; err != nil || string(b) != want {
		t.Errorf("round 2 answers (%v):\n%s\n--- want\n%s", err, b, want)
	}
	if _, err := os.Stat(AnswerBase(m.dir, "panel", 1) + ".txt"); err == nil {
		t.Error("sending round 2 wrote round 1's answers file")
	}
	if d := LoadDraft(AnswerBase(m.dir, "panel", 1) + ".draft.json"); d.Choices[1] != "B" || d.Notes[1] != "round one note" {
		t.Errorf("round 1's draft should stay as it was: %#v", d)
	}
}

// A deck rewritten with fewer open items while it is on screen: the view
// stays inside the deck, and answers to items no longer asked are not sent.
func TestDeckShrinksWhileOpen(t *testing.T) {
	m, _ := freshDeck(t)
	deckPress(m, "a", "tab", "y", "tab", "b") // 1A, 2A, 3B, on item 3
	rewriteDeck(t, m, func(d *Deck) {
		d.Items[1].Decided = "2A — Ship the R key: Approve"
		d.Items[2].Decided = "3B — Note editor: $EDITOR on a temp file"
	})
	if open := len(m.dv.open()); open != 1 || m.dv.cur > open {
		t.Fatalf("with %d open item the view is on page %d", open, m.dv.cur)
	}
	// on the review now: none of these may panic, and the last one goes back to item 1
	deckPress(m, "x", "a", "e", "O", "g", "right", "u", "backspace")
	if v := m.View(); m.dv.cur != 0 || !strings.Contains(v, "Deck: Panel build choices · 1/1") {
		t.Errorf("backspace should show the one open item, counted 1/1 (page %d):\n%s", m.dv.cur, v)
	}
	sendDeck(m)
	if got, want := panelAnswers(t, m), "1A — Where deck files live: decisions/ in the board dir (recommended)"; got != want {
		t.Errorf("answers:\n%s\n--- want\n%s", got, want)
	}
}

// A deck with every item decided has only the review; no key breaks it.
func TestDeckWithNothingOpen(t *testing.T) {
	m, _ := freshDeck(t)
	rewriteDeck(t, m, func(d *Deck) {
		for i := range d.Items {
			d.Items[i].Decided = "decided " + d.Items[i].Title
		}
	})
	deckPress(m, "a", "1", "y", "x", "n", "esc", "e", "O", "g", "u", "R", "o", "left", "right", "backspace", "tab")
	if m.dv == nil {
		t.Fatal("the deck view closed")
	}
	v := pageText(m, 0)
	for _, want := range []string{"Every decision has an answer.", "Decided in earlier rounds", "✓ decided Ship the R key"} {
		if !strings.Contains(v, want) {
			t.Errorf("the review lacks %q:\n%s", want, v)
		}
	}
	if done, total := m.dv.file.Deck.Answered(m.dv.state); done != 0 || total != 0 {
		t.Errorf("Answered = %d/%d, want 0/0", done, total)
	}
}

// A send that cannot write says so and copies nothing: the clipboard must
// not carry answers the waiting session never gets.
func TestSendFailureIsReported(t *testing.T) {
	m, copied := freshDeck(t)
	answers := AnswerBase(m.dir, "panel", 1) + ".txt"
	write(t, filepath.Join(answers, "in-the-way"), "") // a directory where the file goes
	deckPress(m, "a")
	sendDeck(m)
	if got := lastLines(m, 2); !strings.Contains(got, "send failed") || strings.Contains(got, "✓ sent") {
		t.Errorf("footer after a failed send:\n%s", got)
	}
	if len(*copied) != 0 {
		t.Errorf("a failed send copied %q", *copied)
	}
	if d := LoadDraft(m.draftPath(m.dv.file)); d.Choices[1] != "A" {
		t.Errorf("the draft should keep the pick after a failed send: %#v", d)
	}
	ents, _ := os.ReadDir(filepath.Dir(answers))
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("temp file left in answers/: %s", e.Name())
		}
	}
}

// Sending again from the view: other answers replace the file and say so on
// line 2, dated by the earlier send; the same answers leave it untouched.
func TestResendFromTheView(t *testing.T) {
	m, copied := freshDeck(t)
	p := AnswerBase(m.dir, "panel", 1) + ".txt"
	deckPress(m, "a")
	sendDeck(m)
	first := time.Date(2026, 11, 24, 15, 0, 0, 0, time.UTC)
	if err := os.Chtimes(p, first, first); err != nil {
		t.Fatal(err)
	}
	if m.dv == nil || m.dv.state.Choices[1] != "A" {
		t.Fatal("the view should keep the answers after a send")
	}
	deckPress(m, "b")
	sendDeck(m)
	want := "DECISIONS · panel · round 1\nRe-sent: replaces the answers sent 2026-11-24T15:00:00.000Z\n# Panel build choices\n\n" +
		"1B — Where deck files live: Anywhere, path in board.json\n" + skip2 + "\n" + skip3
	if b, _ := os.ReadFile(p); string(b) != want {
		t.Errorf("re-sent answers:\n%s\n--- want\n%s", b, want)
	}
	second := first.Add(time.Hour)
	if err := os.Chtimes(p, second, second); err != nil {
		t.Fatal(err)
	}
	sendDeck(m)
	if fi, _ := os.Stat(p); !fi.ModTime().Equal(second) {
		t.Errorf("the same answers again rewrote the file (mtime %v)", fi.ModTime())
	}
	if b, _ := os.ReadFile(p); string(b) != want {
		t.Errorf("the same answers again changed the file:\n%s", b)
	}
	if len(*copied) != 3 || (*copied)[2] != want {
		t.Errorf("every send copies what the file holds: %q", *copied)
	}
}

// What loadDecks makes of each file under decisions/ and answers/.
func TestLoadDecks(t *testing.T) {
	dir := t.TempDir()
	dec := func(name, content string) { write(t, filepath.Join(dir, "decisions", name), content) }
	// a confirm item has no options, and a decided item's are not checked (as in the web deck's validate)
	dec("10-ok.json", `{"id":"ok","title":"OK","round":3,"items":[{"n":1,"title":"x","kind":"confirm"},{"n":2,"title":"y","options":[{"key":"A","title":"a"},{"key":"B","title":"b"}]},{"n":3,"title":"z","decided":"3A — z: a","options":[{"title":"a"}]}]}`)
	dec("20-no-round.json", `{"id":"nr","items":[]}`)
	dec("30-negative-round.json", `{"id":"neg","round":-4}`)
	dec("40-cut-short.json", `{"id":"cut","items":[{"n":1,`)
	dec("50-escapes.json", `{"id":"../../escape","round":1}`)
	dec("60-no-id.json", `{"title":"nameless"}`)
	dec("70-items-not-a-list.json", `{"id":"shape","items":{"n":1}}`)
	dec("80-empty.json", ``)
	dec("82-keyless-option.json", `{"id":"keyless","items":[{"n":1,"title":"x","kind":"confirm"},{"n":7,"title":"y","options":[{"key":"A","title":"a"},{"title":"b"}]}]}`)
	dec("84-keys-not-in-order.json", `{"id":"order","items":[{"n":4,"title":"y","options":[{"key":"A","title":"a"},{"key":"A","title":"b"}]}]}`)
	dec(".90-hidden.json", `{"id":"hidden"}`)
	dec("notes.txt", `{"id":"txt"}`)
	dec("dir.json/inner.json", `{"id":"inner"}`)
	write(t, AnswerBase(dir, "ok", 3)+".txt", "DECISIONS · ok · round 3")
	write(t, AnswerBase(dir, "ok", 3)+".ack", "\n  action plan coming  \nsecond line\n")
	write(t, AnswerBase(dir, "ok", 3)+".draft.json", `{"choices":{"1":"A"},"notes":{}}`)
	write(t, AnswerBase(dir, "nr", 2)+".txt", "answers of another round")
	write(t, AnswerBase(dir, "nr", 1)+".ack", "  \n")
	write(t, AnswerBase(dir, "neg", 1)+".draft.json", `{"choices":{"1":"B"}`)

	s := Load(dir)
	type row struct {
		name, id, ack, choice string
		round                 int
		sent, err             bool
	}
	want := []row{
		{name: "10-ok.json", id: "ok", round: 3, sent: true, ack: "action plan coming", choice: "A"},
		{name: "20-no-round.json", id: "nr", round: 1},
		{name: "30-negative-round.json", id: "neg", round: 1},
		{name: "40-cut-short.json", err: true},
		{name: "50-escapes.json", err: true},
		{name: "60-no-id.json", err: true},
		{name: "70-items-not-a-list.json", err: true},
		{name: "80-empty.json", err: true},
		{name: "82-keyless-option.json", err: true},
		{name: "84-keys-not-in-order.json", err: true},
	}
	wantErr := map[string]string{
		"82-keyless-option.json":    `decisions/82-keyless-option.json: item 7: option 2 has key "", want "B" (option keys run A, B, C…)`,
		"84-keys-not-in-order.json": `decisions/84-keys-not-in-order.json: item 4: option 2 has key "A", want "B" (option keys run A, B, C…)`,
	}
	var got []row
	for _, f := range s.Decks {
		r := row{name: f.Name, err: f.Err != nil, sent: f.Sent, ack: f.Ack, choice: f.State.Choices[1]}
		if f.Err == nil {
			r.id, r.round = f.Deck.ID, f.Deck.Round
		} else if !strings.Contains(f.Err.Error(), "decisions/"+f.Name) {
			t.Errorf("the error of %s does not name the file: %v", f.Name, f.Err)
		}
		if w := wantErr[f.Name]; w != "" && (f.Err == nil || f.Err.Error() != w) {
			t.Errorf("%s: error %v, want %s", f.Name, f.Err, w)
		}
		if f.State.Choices == nil || f.State.Notes == nil {
			t.Errorf("%s: a deck file needs a usable state, got %#v", f.Name, f.State)
		}
		got = append(got, r)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("decks:\n%+v\n--- want\n%+v", got, want)
	}
	if n := len(errItems(s)); n != 7 {
		t.Errorf("%d errors reach the header, want the 7 broken decks: %v", n, errItems(s))
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape-r1.txt")); err == nil {
		t.Error("a deck id with path separators reached the file system")
	}
	if n := len(unsent(s)); n != 2 {
		t.Errorf("%d decks wait for answers, want 2 (a broken deck and a sent one do not)", n)
	}

	for _, c := range []struct {
		id   string
		want int
	}{{"ok", 3}, {"10-ok", 3}, {"nr", 1}, {"cut", 1}, {"40-cut-short", 1}, {"absent", 1}} {
		if got := DeckRound(dir, c.id); got != c.want {
			t.Errorf("DeckRound(%q) = %d, want %d", c.id, got, c.want)
		}
	}
	if got := DeckRound(filepath.Join(dir, "no-such-board"), "ok"); got != 1 {
		t.Errorf("DeckRound without a board = %d, want 1", got)
	}
}
