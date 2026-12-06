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

func TestProbePartialDraft(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d.json")
	write(t, p, `{"choices":{"1":"B"},"notes":7}`)
	t.Logf("partial draft: %#v", LoadDraft(p))
}
