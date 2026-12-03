package board

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func TestStepDuration(t *testing.T) {
	cases := []struct {
		started, ended, want string
	}{
		{"2026-10-26T11:05:00-05:00", "2026-10-26T11:14:00-05:00", "9m"},
		{"2026-10-26T11:05:00-05:00", "2026-10-26T11:05:42-05:00", "42s"},
		{"2026-10-26T11:00:00-05:00", "2026-10-26T12:30:00-05:00", "1h30m"},
		{"2026-10-26T16:05:00Z", "2026-10-26T11:14:00-05:00", "9m"}, // mixed zones
		{"", "2026-10-26T11:14:00-05:00", ""},
		{"2026-10-26T11:05:00-05:00", "", ""},
		{"garbage", "2026-10-26T11:14:00-05:00", ""},
		{"2026-10-26T11:14:00-05:00", "2026-10-26T11:05:00-05:00", "0s"}, // ended before started
	}
	for _, c := range cases {
		if got := stepDur(Step{Started: c.started, Ended: c.ended}); got != c.want {
			t.Errorf("stepDur(%q, %q) = %q, want %q", c.started, c.ended, got, c.want)
		}
	}
}

func TestFmtDur(t *testing.T) {
	cases := map[time.Duration]string{
		-time.Second:                    "0s",
		59 * time.Second:                "59s",
		9 * time.Minute:                 "9m",
		59*time.Minute + 59*time.Second: "59m",
		time.Hour:                       "1h00m",
		26*time.Hour + 5*time.Minute:    "26h05m",
	}
	for d, want := range cases {
		if got := fmtDur(d); got != want {
			t.Errorf("fmtDur(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestStale(t *testing.T) {
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		state string
		age   time.Duration
		want  bool
	}{
		{"working", 11 * time.Minute, true},
		{"working", 10 * time.Minute, false}, // more than 10 minutes, not equal
		{"working", 9 * time.Minute, false},
		{"waiting", time.Hour, false},
		{"done", time.Hour, false},
		{"blocked", time.Hour, false},
	}
	for _, c := range cases {
		s := &Snapshot{Status: Status{State: c.state}, Updated: now.Add(-c.age)}
		if got := isStale(s, now); got != c.want {
			t.Errorf("isStale(%s, %v) = %v, want %v", c.state, c.age, got, c.want)
		}
	}
	if isStale(&Snapshot{Status: Status{State: "working"}}, now) {
		t.Error("isStale with no mtime should be false")
	}
}

// Glamour's standard styles pad inline code with a space on each side.
func TestInlineCodeNoPadding(t *testing.T) {
	sec := Section{Name: "10-x.md", Title: "X", Kind: "md", Body: []byte("Viewer: `~/repos/Kaze/board` (main)\n")}
	for _, r := range []*Renderer{{}, {Color: true, Dark: true}, {Color: true}} {
		r.init()
		got := ansi.Strip(strings.Join(r.markdown(sec, 80), "\n"))
		if !strings.Contains(got, "Viewer: ~/repos/Kaze/board (main)") {
			t.Errorf("Color=%v Dark=%v: inline code is padded: %q", r.Color, r.Dark, got)
		}
	}
}

// Inline code is cyan (ANSI 6) with no background in both live styles, not
// Glamour's red on grey.
func TestInlineCodeCyan(t *testing.T) {
	sec := Section{Name: "10-x.md", Title: "X", Kind: "md", Body: []byte("run `go test` now\n")}
	for _, dark := range []bool{true, false} {
		r := &Renderer{Color: true, Dark: dark}
		r.init()
		got := strings.Join(r.markdown(sec, 80), "\n")
		i := strings.Index(got, "go test")
		if i < 0 {
			t.Fatalf("dark=%v: no code in %q", dark, got)
		}
		// the escape sequence right before the code text
		pre := got[strings.LastIndex(got[:i], "\x1b["):i]
		if !strings.Contains(pre, "36") || strings.Contains(pre, "38;5;203") || strings.Contains(pre, "48;5;") {
			t.Errorf("dark=%v: inline code styled %q, want cyan (36) and no background", dark, pre)
		}
	}
}

// The header separator must not run under a bar that has no header text.
func TestTableSeparatorUnderHeadersOnly(t *testing.T) {
	tb := &Table{
		Columns: []Column{{Name: "Zone"}, {Name: "Size", Align: "right", Bar: true}},
		Rows:    [][]Cell{{{Text: "a"}, {Text: "10G", V: 10, HasV: true}}, {{Text: "bb"}, {Text: "5G", V: 5, HasV: true}}},
	}
	r := &Renderer{}
	r.init()
	lines := r.table(tb, 60)
	head, sep := lines[0], lines[1]
	if ansi.StringWidth(sep) > ansi.StringWidth(head) {
		t.Errorf("separator wider than header:\n%q\n%q", head, sep)
	}
	hr, sr := []rune(head), []rune(sep)
	for i, c := range sr {
		if c == '─' && (i >= len(hr) || hr[i] == ' ') {
			t.Errorf("separator cell %d has no header above it:\n%s\n%s", i, head, sep)
			break
		}
	}
}

func TestFitStep(t *testing.T) {
	text40 := strings.Repeat("t", 40)
	note30 := strings.Repeat("n", 30)
	cases := []struct {
		name, text, note string
		room             int
		wantText         string
		wantNote         string
	}{
		{"fits", "short", "note", 20, "short", "note"},
		{"note shrinks first", "0123456789", note30, 25, "0123456789", strings.Repeat("n", 11) + "…"},
		{"then text, note kept at 6", text40, note30, 30, strings.Repeat("t", 20) + "…", "nnnnn…"},
		{"text never below 20: note dropped", text40, note30, 25, strings.Repeat("t", 24) + "…", ""},
		{"no note", text40, "", 10, strings.Repeat("t", 9) + "…", ""},
	}
	for _, c := range cases {
		gt, gn := fitStep(c.text, c.note, c.room)
		if gt != c.wantText || gn != c.wantNote {
			t.Errorf("%s: fitStep = %q, %q; want %q, %q", c.name, gt, gn, c.wantText, c.wantNote)
		}
		if gn != "" && ansi.StringWidth(gt+noteSep+gn) > c.room {
			t.Errorf("%s: %q overflows %d cells", c.name, gt+noteSep+gn, c.room)
		}
	}
}

func TestCollapseFinished(t *testing.T) {
	s := &Snapshot{Status: Status{State: "working"}, Board: BoardFile{Steps: []Step{
		{Text: "one", State: "done", Started: "2026-10-26T10:00:00Z", Ended: "2026-10-26T10:05:00Z"},
		{Text: "latest", State: "done", Started: "2026-10-26T10:05:00Z", Ended: "2026-10-26T10:30:00Z"},
		{Text: "three", State: "done", Started: "2026-10-26T10:10:00Z", Ended: "2026-10-26T10:20:00Z"},
		{Text: "skipped", State: "skipped"},
		{Text: "now", State: "active", Started: "2026-10-26T10:30:00Z"},
	}}}
	now := time.Date(2026, 10, 26, 10, 40, 0, 0, time.UTC)
	got := Once(s, 60, now, Options{})
	if !strings.Contains(got, "✅ 4 · last: latest") || !strings.Contains(got, "25m\n") || strings.Contains(got, "three") {
		t.Errorf("collapsed plan:\n%s", got)
	}
	exp := Once(s, 60, now, Options{Expand: true})
	for _, w := range []string{"one", "latest", "three", "skipped"} {
		if !strings.Contains(exp, w) {
			t.Errorf("expanded plan misses %q:\n%s", w, exp)
		}
	}
	s.Board.Steps = s.Board.Steps[1:] // three finished: shown one by one
	if got := Once(s, 60, now, Options{}); strings.Contains(got, "· last:") {
		t.Errorf("3 finished steps should not collapse:\n%s", got)
	}
}

// One blank line separates the fixed area, Plan, Details and Log; none
// between a subsection title and its body.
func TestBlankLinesBetweenSections(t *testing.T) {
	s := &Snapshot{
		Status:   Status{State: "working", Text: "x"},
		Board:    BoardFile{Title: "T", Steps: []Step{{Text: "s", State: "todo"}}},
		Sections: []Section{{Name: "10-a.md", Title: "A", Kind: "md", Body: []byte("alpha\n")}},
		Log:      []LogEntry{{Text: "entry"}},
	}
	got := Once(s, 40, time.Now(), Options{})
	lines := strings.Split(got, "\n")
	idx := func(prefix string) int {
		for i, l := range lines {
			if strings.HasPrefix(l, prefix) {
				return i
			}
		}
		t.Fatalf("no line starting %q in\n%s", prefix, got)
		return -1
	}
	// with nothing open the fixed area is title, status, the ✓ line and its
	// rule, right above the first block
	if i := idx("📋 Plan"); i != 4 || lines[i-1] != strings.Repeat("─", 40) || !strings.HasPrefix(lines[2], "✓ nothing on you") {
		t.Errorf("want the ✓ line, the rule as line 4 and the plan right under it:\n%s", got)
	}
	for _, h := range []string{"🔎 Details", "📜 Log"} {
		i := idx(h)
		if lines[i-1] != "" || (i > 1 && lines[i-2] == "") {
			t.Errorf("want exactly one blank line before %q:\n%s", h, got)
		}
	}
	if i := idx("A"); lines[i+1] == "" || lines[i-1] == "" {
		t.Errorf("subsection title should sit between its heading and body:\n%s", got)
	}
}

func TestChecksSummary(t *testing.T) {
	pass := &Checks{Checks: []Check{{Name: "a", OK: true}, {Name: "b", OK: true, Detail: "8 tests"}}}
	fail := &Checks{Checks: []Check{{Name: "a", OK: true}, {Name: "b", OK: false, Detail: "boom"}, {Name: "c", OK: false}}}
	r := &Renderer{}
	r.init()
	if got := r.checks(pass, 60).lines; len(got) != 1 || got[0] != "✅ 2/2 checks" {
		t.Errorf("all pass: %q", got)
	}
	want := []string{"❌ 2/3 checks failed", "  ❌ b — boom", "  ❌ c"}
	if got := r.checks(fail, 60).lines; strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("some fail: %q, want %q", got, want)
	}
	r.AllChecks = true
	want = []string{"❌ 2/3 checks failed", "  ✅ a", "  ❌ b — boom", "  ❌ c"}
	if got := r.checks(fail, 60).lines; strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("all checks: %q, want %q", got, want)
	}
	if got := r.checks(pass, 60).lines; len(got) != 3 {
		t.Errorf("all checks, all pass: %q", got)
	}
}

func TestSortAgents(t *testing.T) {
	now := time.Date(2026, 10, 26, 14, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return now.Add(-time.Duration(min) * time.Minute) }
	in := []Agent{
		{ID: "short", Started: at(5)},
		{ID: "long", Started: at(50)},
		{ID: "over-small", Started: at(25), ExpectMin: 20},
		{ID: "failed-new", Started: at(2), Failed: true},
		{ID: "within", Started: at(40), ExpectMin: 60},
		{ID: "over-big", Started: at(45), ExpectMin: 10},
		{ID: "failed-old", Started: at(30), Failed: true},
	}
	var got []string
	for _, a := range sortAgents(in, now) {
		got = append(got, a.ID)
	}
	want := "failed-old failed-new over-big over-small long within short"
	if strings.Join(got, " ") != want {
		t.Errorf("sortAgents = %v, want %s", got, want)
	}
	if in[0].ID != "short" {
		t.Error("sortAgents must not reorder its input")
	}
}

// itemRows drops the group labels and the ✓ line from uncoloured header
// group lines, leaving the item rows.
func itemRows(lines []string) []string {
	var out []string
	for _, l := range lines {
		if l == "" || l[0] >= 'A' && l[0] <= 'Z' || strings.HasPrefix(l, "✓") {
			continue
		}
		out = append(out, l)
	}
	return out
}

func TestAgentsCapped(t *testing.T) {
	now := time.Date(2026, 10, 26, 14, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return now.Add(-time.Duration(min) * time.Minute) }
	r := &Renderer{}
	r.init()
	mk := func(n, failed, over int) *Snapshot {
		s := &Snapshot{}
		for i := 0; i < n; i++ {
			a := Agent{ID: fmt.Sprint(i), Name: fmt.Sprintf("agent %d", i), Started: at(10 + i)}
			switch {
			case i < failed:
				a.Failed = true
			case i < failed+over:
				a.ExpectMin = 5
			}
			s.Agents = append(s.Agents, a)
		}
		return s
	}
	// the header shows at most six item rows, sorted, and +N for the rest
	// of a group; a lists every agent
	cases := []struct {
		n, failed, over int
		all             bool
		lines           int
		first, summary  string
	}{
		{3, 0, 0, false, 3, "🤖  agent 2", ""},    // fits: no summary
		{8, 1, 2, false, 6, "🤖  agent 2", " +2"}, // over ones first; RUNNING keeps 5, FAILED its 1
		{9, 0, 0, false, 6, "🤖  agent 8", " +3"}, // only running: six rows
		{8, 1, 2, true, 8, "❌ agent 0", ""},      // all
	}
	for _, c := range cases {
		var got []string
		if c.all {
			got = r.agents(mk(c.n, c.failed, c.over), 80, now).lines
		} else {
			got = itemRows(r.groups(mk(c.n, c.failed, c.over), 80, now))
		}
		if len(got) != c.lines {
			t.Errorf("%+v: %d lines, want %d:\n%s", c, len(got), c.lines, strings.Join(got, "\n"))
			continue
		}
		if !strings.HasPrefix(got[0], c.first) {
			t.Errorf("%+v: first %q, want %q", c, got[0], c.first)
		}
		plus := 0
		for _, l := range got {
			if c.summary != "" && strings.HasSuffix(l, c.summary) {
				plus++
			}
			if c.summary == "" && strings.Contains(l, "+") {
				t.Errorf("%+v: unexpected summary %q", c, l)
			}
		}
		if c.summary != "" && plus != 1 {
			t.Errorf("%+v: want one row ending %q:\n%s", c, c.summary, strings.Join(got, "\n"))
		}
	}
}

// Groups come in order ON YOU, RUNNING, WAITING ON OTHERS, FAILED, ERRORS,
// each with a dim `LABEL · N` line and a dashed rule; empty ones share one
// ✓ line at the end; a cut group's last shown row ends with +N.
func TestHeaderGroups(t *testing.T) {
	now := time.Date(2026, 10, 26, 14, 0, 0, 0, time.UTC)
	r := &Renderer{}
	r.init()
	full := &Snapshot{
		Board: BoardFile{
			Pending: []Pending{{Text: "approve", Link: "https://x"}},
			Steps: []Step{{Text: "hook", State: "failed", Note: "blocked"}, {Text: "ok", State: "done"},
				{Text: "CI", State: "external", Note: "Actions", Started: now.Add(-12 * time.Minute).Format(time.RFC3339), Link: "https://ci"}},
		},
		BoardErr: fmt.Errorf("board.json: bad"),
		Agents:   []Agent{{ID: "r", Name: "runner", Started: now.Add(-time.Minute)}, {ID: "f", Name: "broken", Failed: true}},
	}
	cases := []struct {
		name string
		edit func(s *Snapshot)
		want []string // line prefixes, labels included
	}{
		{"all categories", func(*Snapshot) {}, []string{
			"ON YOU · 1 ╌", "📥  approve", "RUNNING · 1 ╌", "🤖  runner", "WAITING ON OTHERS · 1 ╌", "⏳  CI",
			"FAILED · 2 ╌", "❌  broken", "❌  hook", "ERRORS · 1 ╌", "⚠️  board.json: bad"}},
		{"no pending, no agents", func(s *Snapshot) { s.Board.Pending, s.Agents = nil, nil }, []string{
			"WAITING ON OTHERS · 1", "⏳  CI", "FAILED · 1", "❌  hook", "ERRORS · 1", "⚠️  board.json: bad",
			"✓ nothing on you · no agents"}},
		{"only running", func(s *Snapshot) { s.Board.Pending, s.Board.Steps, s.BoardErr, s.Agents = nil, nil, nil, s.Agents[:1] }, []string{
			"RUNNING · 1", "🤖  runner", "✓ nothing on you · nothing external · no failures · no errors"}},
		{"nothing", func(s *Snapshot) { *s = Snapshot{} }, []string{
			"✓ nothing on you · no agents · nothing external · no failures · no errors"}},
	}
	for _, c := range cases {
		s := *full
		s.Board.Pending = append([]Pending(nil), full.Board.Pending...)
		c.edit(&s)
		got := r.groups(&s, 80, now)
		if len(got) != len(c.want) {
			t.Errorf("%s: %d lines, want %d:\n%s", c.name, len(got), len(c.want), strings.Join(got, "\n"))
			continue
		}
		for i, w := range c.want {
			if !strings.HasPrefix(got[i], w) {
				t.Errorf("%s: line %d = %q, want %q…", c.name, i, got[i], w)
			}
		}
		if last := got[len(got)-1]; strings.HasPrefix(last, "✓") && strings.HasSuffix(last, " · ") {
			t.Errorf("%s: ✓ line %q", c.name, last)
		}
	}
	// a label's dashed rule runs to the right edge
	if l := r.groups(full, 80, now)[0]; ansi.StringWidth(l) != 80 || !strings.HasSuffix(l, "╌") {
		t.Errorf("label = %q (%d cells), want a rule to the edge", l, ansi.StringWidth(l))
	}
	// pending rows: the text without its link, a `↗` on the right
	got := r.groups(full, 80, now)[1]
	if strings.Contains(got, "https://x") || !strings.HasPrefix(got, "📥  approve") || !strings.HasSuffix(got, "↗") {
		t.Errorf("pending row = %q", got)
	}
	// external rows: the note, the time since it started and ↗, no url
	if got := r.groups(full, 80, now)[5]; !strings.Contains(got, "Actions") || !strings.HasSuffix(got, "12m ↗") || strings.Contains(got, "https://ci") {
		t.Errorf("external row = %q", got)
	}
	// in color the text is a hyperlink to the link; a path becomes file://
	rc := &Renderer{Color: true}
	rc.init()
	link := &Snapshot{}
	link.Board.Pending = []Pending{{Text: "approve", Link: "https://x"}, {Text: "push", Link: "/home/m/repo"}}
	rows := rc.groups(link, 80, now)
	if !strings.Contains(rows[1], ansi.SetHyperlink("https://x")) || !strings.Contains(rows[2], ansi.SetHyperlink("file:///home/m/repo")) {
		t.Errorf("color pending rows lack hyperlinks: %q", rows[1:3])
	}
	if got := ansi.Strip(rows[1]); strings.Contains(got, "https://x") || !strings.HasSuffix(got, "↗") {
		t.Errorf("color pending row shows its link: %q", got)
	}
}

// Six item rows at most across groups: every non-empty group keeps one,
// the rest go to the earliest; a cut group's last row ends with +N.
func TestHeaderCap(t *testing.T) {
	if got := fmt.Sprint(allocRows([]int{10, 2, 1, 2, 1}, 6)); got != "[2 1 1 1 1]" {
		t.Errorf("allocRows = %s", got)
	}
	if got := fmt.Sprint(allocRows([]int{3, 0, 9, 0, 0}, 6)); got != "[3 0 3 0 0]" {
		t.Errorf("allocRows = %s", got)
	}
	now := time.Date(2026, 10, 26, 14, 0, 0, 0, time.UTC)
	r := &Renderer{}
	r.init()
	s := &Snapshot{}
	for i := 0; i < 9; i++ {
		s.Board.Pending = append(s.Board.Pending, Pending{Text: fmt.Sprintf("p%d", i), Added: now.Add(-time.Minute).Format(time.RFC3339)})
	}
	s.Agents = []Agent{{Name: "a"}, {Name: "b"}}
	got := r.groups(s, 80, now)
	rows := itemRows(got)
	if len(rows) != 6 || !strings.HasPrefix(got[0], "ON YOU · 9") || !strings.HasPrefix(got[6], "RUNNING · 2") {
		t.Fatalf("want 6 item rows, ON YOU · 9 then RUNNING · 2:\n%s", strings.Join(got, "\n"))
	}
	if !strings.HasSuffix(rows[4], "[1m] +4") || !strings.HasSuffix(rows[5], " +1") || strings.Contains(rows[3], "+") {
		t.Errorf("want +4 on the last pending row and +1 on the agent row:\n%s", strings.Join(got, "\n"))
	}
	// labels and the ✓ line do not count toward the six
	if len(got) != 6+2+1 || !strings.HasPrefix(got[len(got)-1], "✓ nothing external · no failures · no errors") {
		t.Errorf("want 2 labels and the ✓ line besides the rows:\n%s", strings.Join(got, "\n"))
	}
}

// A pending item's age: dim under 1 h, yellow from 1 h, red bold from 4 h;
// in brackets without 256 colours, a tinted background with them; no age
// without `added`.
func TestPendingAge(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }
	s := &Snapshot{}
	s.Board.Pending = []Pending{{Text: "a", Added: ago(59 * time.Minute)}, {Text: "b", Added: ago(time.Hour)}, {Text: "c", Added: ago(4*time.Hour + 5*time.Minute)}, {Text: "d"}, {Text: "e", Added: "garbage"}}

	plain := &Renderer{}
	plain.init()
	rows := plain.groups(s, 60, now)[1:6]
	for i, w := range []string{"[59m]", "[1h00m]", "[4h05m]"} {
		if !strings.HasSuffix(rows[i], w) {
			t.Errorf("row %d = %q, want it to end %s", i, rows[i], w)
		}
	}
	for _, r := range rows[3:] {
		if strings.ContainsAny(r, "[]") {
			t.Errorf("no age without a valid added: %q", r)
		}
	}

	withColor(t) // 16 colours: brackets, yellow, red bold
	r16 := &Renderer{Color: true}
	r16.init()
	if r16.tint {
		t.Fatal("16 colours should not tint")
	}
	want16 := []string{"\x1b[90m[59m]", "\x1b[33m[1h00m]", "\x1b[1;31m[4h05m]"}
	for i, w := range want16 {
		if got := r16.ageBadge(now.Sub(now.Add(-[]time.Duration{59 * time.Minute, time.Hour, 4*time.Hour + 5*time.Minute}[i]))); !strings.HasPrefix(got, w) {
			t.Errorf("16-colour badge %d = %q, want prefix %q", i, got, w)
		}
	}

	lipgloss.SetColorProfile(termenv.ANSI256) // withColor restores it
	for _, dark := range []bool{true, false} {
		r256 := &Renderer{Color: true, Dark: dark}
		r256.init()
		got := []string{r256.ageBadge(59 * time.Minute), r256.ageBadge(time.Hour), r256.ageBadge(4 * time.Hour)}
		if !r256.tint || ansi.Strip(got[1]) != " 1h00m " || !strings.Contains(got[0], "48;5;") || got[0] == got[1] || got[1] == got[2] {
			t.Errorf("dark %v: 256-colour badges = %q, want tinted, padded and distinct", dark, got)
		}
	}
}

// The status line shows only non-zero counts, as chips in color, plain
// text without; nothing at all when every count is zero.
func TestCountsNonZero(t *testing.T) {
	now := time.Date(2026, 10, 26, 14, 0, 0, 0, time.UTC)
	s := &Snapshot{Board: BoardFile{Pending: []Pending{{Text: "a"}}, Steps: []Step{{State: "external"}, {State: "external"}}}}
	r := &Renderer{}
	if got := strings.Split(r.Render(s, 60, now).Top, "\n")[1]; !strings.HasSuffix(got, " 📥1 ⏳2") || strings.ContainsAny(got, "❌🤖⚠") {
		t.Errorf("counts = %q, want only 📥1 ⏳2", got)
	}
	if got := strings.Split(r.Render(&Snapshot{}, 60, now).Top, "\n")[1]; strings.ContainsAny(got, "📥❌🤖⏳") {
		t.Errorf("all zero should show no counts: %q", got)
	}
	withColor(t)
	rc := &Renderer{Color: true}
	rc.init()
	if got := rc.counts(s, lipgloss.Style{}); !strings.Contains(got, rc.st.chip.Render(" 📥1 ")) || strings.Contains(got, "❌") {
		t.Errorf("color counts = %q, want chips for the non-zero ones only", got)
	}
	// inside the done band they are plain text on it
	if got := rc.counts(s, rc.st.doneBand); strings.Contains(got, rc.st.chip.Render(" 📥1 ")) || !strings.Contains(ansi.Strip(got), "📥1 ⏳2") {
		t.Errorf("band counts = %q", got)
	}
}

// The fixed area grows with its content; the title and status lines and
// the closing rule stay.
func TestHeaderShape(t *testing.T) {
	now := time.Date(2026, 10, 26, 14, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		s     *Snapshot
		lines int
	}{
		{&Snapshot{}, 4},
		{&Snapshot{Status: Status{State: "done", Text: "ok"}}, 4},
		{&Snapshot{Board: BoardFile{Pending: []Pending{{Text: "a"}, {Text: "b"}, {Text: "c"}, {Text: "d"}}}, Agents: []Agent{{Name: "x"}}}, 2 + 2 + 5 + 1 + 1},
	} {
		r := &Renderer{}
		top := strings.Split(r.Render(c.s, 60, now).Top, "\n")
		if len(top) != c.lines || top[len(top)-1] != strings.Repeat("─", 60) {
			t.Errorf("fixed area is %d lines, want %d ending in a rule:\n%s", len(top), c.lines, strings.Join(top, "\n"))
		}
		if !strings.HasPrefix(top[0], "⚪ (untitled)") && !strings.HasPrefix(top[0], "🟢 (untitled)") {
			t.Errorf("title line = %q", top[0])
		}
	}
}

// TestAgentsHidden: `a` has something to show exactly when an agent did not
// make it into the header groups, however few agents there are.
func TestAgentsHidden(t *testing.T) {
	run := Agent{Name: "r"}
	bad := Agent{Name: "f", Failed: true}
	pend := []Pending{{Text: "p"}}
	many := []Pending{{Text: "a"}, {Text: "b"}, {Text: "c"}, {Text: "d"}, {Text: "e"}, {Text: "f"}}
	cases := []struct {
		name    string
		pending []Pending
		agents  []Agent
		failed  int // failed steps
		want    bool
	}{
		{"six agents fit", nil, []Agent{run, run, run, run, run, run}, 0, false},
		{"seven agents", nil, []Agent{run, run, run, run, run, run, run}, 0, true},
		{"pending pushes a running agent out", many, []Agent{run, run}, 0, true},
		{"failed agent still fits", pend, []Agent{bad}, 3, false},
		{"failed agents compete with pending", many, []Agent{bad, bad}, 0, true},
		{"no agents", pend, nil, 5, false},
	}
	for _, c := range cases {
		s := &Snapshot{Agents: c.agents}
		s.Board.Pending = c.pending
		for i := 0; i < c.failed; i++ {
			s.Board.Steps = append(s.Board.Steps, Step{State: "failed"})
		}
		if got := agentsHidden(s); got != c.want {
			t.Errorf("%s: agentsHidden = %v, want %v", c.name, got, c.want)
		}
	}
}

// Header rows and plan rows share the right rail: a long title is cut at
// the same column whatever the length of its right part.
func TestRightRail(t *testing.T) {
	now := time.Date(2026, 10, 26, 14, 0, 0, 0, time.UTC)
	r := &Renderer{}
	r.init()
	long := strings.Repeat("x", 100)
	a := r.stepLine("✅", long, "", r.st.done, r.st.dim, "2m", r.st.dim, lipgloss.Style{}, 80)
	b := r.stepLine("✅", long, "", r.st.done, r.st.dim, "1h05m", r.st.dim, lipgloss.Style{}, 80)
	if strings.Index(a, "…") != strings.Index(b, "…") || !strings.HasSuffix(a, " 2m") || ansi.StringWidth(a) != 80 {
		t.Errorf("plan rows should cut at one column:\n%s\n%s", a, b)
	}
	if want := 80 - railWidth - 2; ansi.StringWidth(a[:strings.Index(a, "…")+len("…")]) != want {
		t.Errorf("plan text ends at %d cells, want %d: %q", ansi.StringWidth(a[:strings.Index(a, "…")+len("…")]), want, a)
	}
	s := &Snapshot{Board: BoardFile{Pending: []Pending{{Text: long, Added: now.Add(-time.Minute).Format(time.RFC3339)}}}}
	if row := r.groups(s, 80, now)[1]; ansi.StringWidth(row[:strings.Index(row, "…")+len("…")]) != 80-railWidth-2 {
		t.Errorf("header row should cut at the rail too: %q", row)
	}
	if rail(30) != 10 || rail(200) != railWidth {
		t.Errorf("rail(30) = %d, rail(200) = %d", rail(30), rail(200))
	}
}

func TestWindowTitle(t *testing.T) {
	s := &Snapshot{}
	if got := windowTitle(s, "abc"); got != "board: abc" {
		t.Errorf("empty: %q", got)
	}
	s.Board.Pending = []Pending{{Text: "p"}}
	if got := windowTitle(s, "abc"); got != "📥 board: abc" {
		t.Errorf("pending: %q", got)
	}
	s.Decks = []DeckFile{{Deck: Deck{ID: "d", Round: 1}}}
	if got := windowTitle(s, "abc"); got != "🙋 board: abc" {
		t.Errorf("deck and pending: %q, want the deck prefix", got)
	}
}
