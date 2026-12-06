package board

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestProbeOptionWithoutKeyIsNotAPick(t *testing.T) {
	d := Deck{ID: "k", Title: "Keys", Round: 1, Items: []DeckItem{
		{N: 1, Title: "No keys", Options: []DeckOption{{Title: "First"}, {Title: "Second"}}},
	}}
	if got, want := Serialize(&d, newDeckState()), "DECISIONS · k · round 1\n# Keys\n\n1 skipped — No keys"; got != want {
		t.Errorf("nothing picked:\n%s\n--- want\n%s", got, want)
	}
	if done, total := d.Answered(newDeckState()); done != 0 || total != 1 {
		t.Errorf("Answered = %d/%d, want 0/1", done, total)
	}
	// every renderer agrees: no picked dot, no ✓ label, open on the review
	r := &Renderer{}
	f := DeckFile{Deck: d, State: newDeckState()}
	for page, want := range map[int]string{0: "open", 1: "1 still open."} {
		got := strings.Join(r.renderDeck(f, f.State, deckFocus{item: page, opt: -1}, 80).lines, "\n")
		if strings.Contains(got, "●") || strings.Contains(got, "✓") || !strings.Contains(got, want) {
			t.Errorf("page %d shows a pick nobody made (want %q):\n%s", page, want, got)
		}
	}
	// and a keyless option cannot be picked from the keys either
	if s := newDeckState(); d.FillRecommended(s) != 0 || len(s.Choices) != 0 {
		t.Errorf("R filled a keyless option: %#v", s.Choices)
	}
}

func TestProbeNoteSavedAfterDeckShrinks(t *testing.T) {
	m, _ := freshDeck(t)
	deckPress(m, "tab", "tab", "n") // the note on item 3
	rewriteDeck(t, m, func(d *Deck) {
		d.Items[1].Decided = "2A — Ship the R key: Approve"
		d.Items[2].Decided = "3B — Note editor: $EDITOR on a temp file"
	})
	typeBox(m, "about the note editor")
	if m.dv.state.General != "" || m.dv.state.Notes[1] != "" {
		t.Errorf("the note on item 3 became general %q / item 1 note %q", m.dv.state.General, m.dv.state.Notes[1])
	}
	sendDeck(m)
	if got := panelAnswers(t, m); strings.Contains(got, "General notes:") {
		t.Errorf("the answers carry an item note as the general note:\n%s", got)
	}
}

func TestProbeNoteSavedAfterItemsMove(t *testing.T) {
	m, _ := freshDeck(t)
	deckPress(m, "tab", "n") // the note on item 2, "Ship the R key"
	rewriteDeck(t, m, func(d *Deck) { d.Items[0].Decided = "1A — Where deck files live: x" })
	typeBox(m, "about the R key")
	if m.dv.state.Notes[3] != "" || m.dv.state.Notes[2] != "about the R key" {
		t.Errorf("the note on item 2 was saved as %#v", m.dv.state.Notes)
	}
}

func TestProbePartialDraft(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d.json")
	write(t, p, `{"choices":{"1":"B"},"notes":7}`)
	t.Logf("partial draft: %#v", LoadDraft(p))
}

func TestProbeOtherAndOptNoteFollowTheItem(t *testing.T) {
	m, _ := freshDeck(t)
	deckPress(m, "tab", "O") // Other on item 2
	rewriteDeck(t, m, func(d *Deck) { d.Items[0].Decided = "1A — Where deck files live: x" })
	if foot := m.deckFooter(); !strings.Contains(foot, "Other for 2. ") {
		t.Errorf("the box is named after another item:\n%s", foot)
	}
	if open := m.dv.open(); open[m.dv.cur].N != 2 {
		t.Errorf("the page under the box shows item %d, want 2", open[m.dv.cur].N)
	}
	typeBox(m, "later")
	if m.dv.state.Other[2] != "later" || len(m.dv.state.Other) != 1 {
		t.Errorf("the Other text of item 2 was saved as %#v", m.dv.state.Other)
	}

	deckPress(m, "e") // the note on an option of item 2
	key := m.dv.editKey
	rewriteDeck(t, m, func(d *Deck) { d.Items[1].Decided = "2A — Ship the R key: Approve" })
	if foot := m.deckFooter(); !strings.Contains(foot, "Item 2 is no longer open") {
		t.Errorf("the box does not say its item is gone:\n%s", foot)
	}
	typeBox(m, "too late")
	if got := m.dv.state.OptNotes; got[2][key] != "too late" || len(got) != 1 {
		t.Errorf("the note on %d%s was saved as %#v", 2, key, got)
	}
	if !strings.Contains(m.dv.status, "item 2 is no longer open: text kept in the draft, not sent") {
		t.Errorf("no hint that the text was set aside: %q", m.dv.status)
	}
	if d := LoadDraft(m.draftPath(m.dv.file)); d.OptNotes[2][key] != "too late" {
		t.Errorf("the text is not in the draft: %#v", d)
	}
	sendDeck(m)
	if got := panelAnswers(t, m); strings.Contains(got, "too late") || strings.Contains(got, "later") {
		t.Errorf("text of a decided item was sent:\n%s", got)
	}
}
