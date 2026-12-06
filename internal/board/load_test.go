package board

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

var loadNow = time.Date(2026, 10, 26, 14, 0, 0, 0, time.UTC)

// A board.json that is malformed or half there never takes the rest of the
// board with it: the error is in the snapshot and in the frame, what did
// parse is kept, and the other files still load and render.
func TestLoadMalformedBoard(t *testing.T) {
	cases := []struct {
		name, board string
		wantErr     bool
		title       string
		steps       int
	}{
		{"empty file", "", true, "", 0},
		{"cut short", `{"title":"Cut","steps":[{"text":"a","state":"do`, true, "", 0},
		{"binary", "\x00\xff\x1b[2J", true, "", 0},
		{"an array", `[{"title":"x"}]`, true, "", 0},
		{"a string", `"board"`, true, "", 0},
		{"two objects", `{"title":"One"}{"title":"Two"}`, true, "", 0},
		{"steps not a list keeps the title", `{"title":"Kept","steps":"soon"}`, true, "Kept", 0},
		{"a step that is not an object keeps the others", `{"title":"Kept","steps":[{"text":"a","state":"done"},7,{"text":"c","state":"todo"}]}`, true, "Kept", 3},
		{"title not a string keeps the steps", `{"title":7,"steps":[{"text":"a","state":"active"}]}`, true, "", 1},
		{"null", `null`, false, "", 0},
		{"null lists", `{"title":"Nulls","steps":null,"pending":null,"prs":null,"running":null,"status":null}`, false, "Nulls", 0},
		{"null entries", `{"title":"Holes","steps":[null,{"text":"b"}],"pending":[null],"prs":[null],"running":[null]}`, false, "Holes", 2},
		{"unknown states and dates", `{"title":"Odd","status":{"state":"exploding","text":"?"},"steps":[{"text":"a","state":"levitating","started":"yesterday","ended":"soon"},{"text":"b","state":"external","started":"never"}],"pending":[{"text":"p","added":"not a date"}],"prs":[{"repo":"","n":-1,"state":"vanished","ci":"?","review":"?"}],"running":[{"name":"","url":"::not a url"}]}`, false, "Odd", 2},
		{"fields the spec does not name", `{"title":"Extra","owner":{"name":"x"},"steps":[{"text":"a","state":"todo","weight":3}]}`, false, "Extra", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, "board.json"), c.board)
			write(t, filepath.Join(dir, "log.jsonl"), `{"ts":"2026-10-26T13:31:00Z","text":"still here"}`+"\n")
			write(t, filepath.Join(dir, "agents.jsonl"), `{"ts":"2026-10-26T13:20:00Z","event":"start","id":"a1","name":"survivor"}`+"\n")
			write(t, filepath.Join(dir, "sections", "10-notes.md"), "kept notes\n")
			s := Load(dir)
			if (s.BoardErr != nil) != c.wantErr {
				t.Fatalf("BoardErr = %v, want an error: %v", s.BoardErr, c.wantErr)
			}
			if s.Board.Title != c.title || len(s.Board.Steps) != c.steps {
				t.Errorf("kept title %q and %d steps, want %q and %d", s.Board.Title, len(s.Board.Steps), c.title, c.steps)
			}
			if s.Missing || len(s.Log) != 1 || len(s.Agents) != 1 || len(s.Sections) != 1 {
				t.Errorf("the other files did not load: missing %v, %d log, %d agents, %d sections", s.Missing, len(s.Log), len(s.Agents), len(s.Sections))
			}
			out := Once(s, 80, loadNow, Options{}) // must not panic on whatever was kept
			for _, want := range []string{"survivor", "kept notes", "still here"} {
				if !strings.Contains(out, want) {
					t.Errorf("the frame lost %q:\n%s", want, out)
				}
			}
			if hasErr := strings.Contains(out, "⚠️  board.json: "); hasErr != c.wantErr {
				t.Errorf("board.json error in the frame: %v, want %v:\n%s", hasErr, c.wantErr, out)
			}
		})
	}
}

// What is not a board directory, and what is an empty one.
func TestLoadMissingAndEmpty(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a-file"), "not a directory")
	for _, p := range []string{filepath.Join(root, "absent"), filepath.Join(root, "a-file")} {
		s := Load(p)
		if !s.Missing {
			t.Errorf("Load(%s) should be missing", p)
		}
		if out := Once(s, 80, loadNow, Options{}); !strings.Contains(out, "waiting for "+p) {
			t.Errorf("a missing board renders %q", out)
		}
	}

	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	s := Load(empty)
	if s.Missing || s.BoardErr != nil || len(errItems(s)) != 0 || !s.Updated.IsZero() {
		t.Errorf("an empty directory is an empty board without errors: %+v", s)
	}
	if out := Once(s, 80, loadNow, Options{}); !strings.Contains(out, "no errors") || strings.Contains(out, "waiting for") {
		t.Errorf("an empty board renders:\n%s", out)
	}

	// a directory where a file is expected is an error on that file only
	odd := filepath.Join(root, "odd")
	write(t, filepath.Join(odd, "board.json", "x"), "")
	write(t, filepath.Join(odd, "status.json", "x"), "")
	write(t, filepath.Join(odd, "agents.jsonl", "x"), "")
	write(t, filepath.Join(odd, "log.jsonl", "x"), "")
	write(t, filepath.Join(odd, "sections"), "a file, not a directory")
	write(t, filepath.Join(odd, "decisions"), "a file, not a directory")
	s = Load(odd)
	if s.Missing || s.BoardErr == nil || len(s.Sections) != 0 || len(s.Decks) != 0 || len(s.Log) != 0 || len(s.Agents) != 0 {
		t.Errorf("directories in place of files: %+v", s)
	}
	// board.json and the two JSONL files each render their own read error
	// (readLines no longer drops one); status.json falls back, per SPEC.md
	if len(s.AgentErrs) != 1 || len(s.LogErrs) != 1 {
		t.Errorf("each unreadable JSONL file is one error: agents %q, log %q", s.AgentErrs, s.LogErrs)
	}
	if out := Once(s, 80, loadNow, Options{}); !strings.Contains(out, "ERRORS · 3") ||
		!strings.Contains(out, "agents.jsonl: line 1: ") || !strings.Contains(out, "log.jsonl: line 1: ") {
		t.Errorf("the unreadable board.json, agents.jsonl and log.jsonl should be the three errors:\n%s", out)
	}
}

// An append caught half way (a last line without its end), blank lines and
// CRLF: every whole line before and after is kept, and each bad line is
// reported with its line number.
func TestJSONLPartialAndOddLines(t *testing.T) {
	dir := t.TempDir()
	lp := filepath.Join(dir, "log.jsonl")
	write(t, lp, `{"ts":"2026-10-26T13:00:00Z","text":"first"}`+"\r\n"+
		"\n"+
		"   \n"+
		`{"ts":"2026-10-26T13:02:00Z","text":"third","kind":"commit"}`+"\n"+
		`{"ts":"2026-10-26T13:02:00Z","text":"same second, later line"}`+"\n"+
		`[1,2]`+"\n"+
		`{"ts":"not a time","text":"undated"}`+"\n"+
		`{"ts":"2026-10-26T13:05:00Z","te`)
	log, errs := loadLog(lp)
	var texts []string
	for _, e := range log {
		texts = append(texts, e.Text)
	}
	if want := []string{"same second, later line", "third", "first", "undated"}; !reflect.DeepEqual(texts, want) {
		t.Errorf("log, newest first = %q, want %q", texts, want)
	}
	if len(errs) != 2 || !strings.HasPrefix(errs[0], "log.jsonl:6: ") || !strings.HasPrefix(errs[1], "log.jsonl:8: ") {
		t.Errorf("want errors on lines 6 and 8, got %q", errs)
	}

	ap := filepath.Join(dir, "agents.jsonl")
	write(t, ap, `{"ts":"2026-10-26T13:00:00Z","event":"start","id":"a","name":"whole"}`+"\r\n"+
		"\n"+
		`{"ts":"2026-10-26T13:01:00Z","event":"start","name":"no id"}`+"\n"+
		`{"ts":"2026-10-26T13:02:00Z","event":"paused","id":"a"}`+"\n"+
		`{"ts":"2026-10-26T13:03:00Z","event":"start","id":7}`+"\n"+
		`{"event":"start","id":"b"}`+"\n"+
		`{"ts":"2026-10-26T13:05:00Z","event":"stop","id":"a","ok":fa`)
	agents, errs := loadAgents(ap)
	if len(agents) != 2 || agents[0].Name != "whole" || agents[0].Failed || agents[1].Name != "b" || !agents[1].Started.IsZero() {
		t.Errorf("agents = %+v, want a (still running: its stop is half written) and b (named by its id, no start time)", agents)
	}
	var lines []string
	for _, e := range errs {
		lines = append(lines, strings.SplitN(e, ": ", 2)[0])
	}
	if want := []string{"agents.jsonl:3", "agents.jsonl:4", "agents.jsonl:5", "agents.jsonl:7"}; !reflect.DeepEqual(lines, want) {
		t.Errorf("errors on %q, want %q (%q)", lines, want, errs)
	}

	s := Load(dir)
	out := Once(s, 100, loadNow, Options{AllAgents: true})
	if !strings.Contains(out, "⚠️6") || len(errItems(s)) != 6 {
		t.Errorf("the header should count the 6 bad lines (%d):\n%s", len(errItems(s)), out)
	}
}

// Each file under sections/ stands alone: a broken, empty or odd one shows
// its own error or its empty form, and its neighbours render.
func TestLoadSectionsOneBrokenDoesNotHideTheRest(t *testing.T) {
	dir := t.TempDir()
	sec := func(name, content string) { write(t, filepath.Join(dir, "sections", name), content) }
	sec("10-first.md", "# First title\nfirst body\n")
	sec("15-only-heading.md", "# Just a heading")
	sec("20-empty.chart.json", "")
	sec("21-null.chart.json", "null")
	sec("22-typo.chart.json", `{"type":"pie","series":[{"label":"a","value":1}]}`)
	sec("23-gauge-no-max.chart.json", `{"type":"gauge","label":"Disk","value":5}`)
	sec("30-ragged.table.json", `{"columns":[{"name":"Name"},{"name":"Size","bar":true}],"rows":[["short"],["full",{"v":2,"text":"2 G"}],["long",3,"beyond the columns"],[]]}`)
	sec("31-bad-cell.table.json", `{"columns":[{"name":"A"}],"rows":[[true]]}`)
	sec("32-no-columns.table.json", `{"rows":[["x"]]}`)
	sec("40-shape.checks.json", `{"checks":"all good"}`)
	sec("41-null.checks.json", `null`)
	sec("90-last.md", "last body\n")
	sec(".50-hidden.md", "hidden")
	sec("notes.txt", "not a section")
	sec("60-dir.md/inner.md", "a directory named like a section")

	s := Load(dir)
	type row struct {
		name, kind, title string
		err               bool
	}
	want := []row{
		{"10-first.md", "md", "First title", false},
		{"15-only-heading.md", "md", "Just a heading", false},
		{"20-empty.chart.json", "chart", "Empty", true},
		{"21-null.chart.json", "chart", "Null", false},
		{"22-typo.chart.json", "chart", "Typo", false},
		{"23-gauge-no-max.chart.json", "chart", "Gauge no max", false},
		{"30-ragged.table.json", "table", "Ragged", false},
		{"31-bad-cell.table.json", "table", "Bad cell", true},
		{"32-no-columns.table.json", "table", "No columns", false},
		{"40-shape.checks.json", "checks", "Shape", true},
		{"41-null.checks.json", "checks", "Null", false},
		{"90-last.md", "md", "Last", false},
	}
	var got []row
	for _, x := range s.Sections {
		got = append(got, row{x.Name, x.Kind, x.Title, x.Err != nil})
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sections:\n%v\n--- want\n%v", got, want)
	}
	if b := s.Sections[0].Body; string(b) != "first body\n" {
		t.Errorf("the heading should leave the body: %q", b)
	}
	if b := s.Sections[1].Body; len(b) != 0 {
		t.Errorf("a file that is only its heading has no body: %q", b)
	}

	out := Once(s, 80, loadNow, Options{})
	for _, want := range []string{
		"first body", "last body",
		"⚠️ 20-empty.chart.json: unexpected end of JSON input",
		`⚠️ unknown chart type ""`,
		`⚠️ unknown chart type "pie"`,
		"Disk ", " 5/0 0%",
		"short", "2 G", "long",
		"⚠️ 31-bad-cell.table.json: cell true: want string, number or {v,text}",
		"⚠️ table has no columns",
		"⚠️ 40-shape.checks.json: ",
		"no checks",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the frame lacks %q", want)
		}
	}
	for _, not := range []string{"beyond the columns", "hidden", "not a section", "a directory named", "NaN", "Inf"} {
		if strings.Contains(out, not) {
			t.Errorf("the frame shows %q", not)
		}
	}
	if t.Failed() {
		t.Logf("frame:\n%s", out)
	}
	if n := len(errItems(s)); n != 3 || !strings.Contains(out, "⚠️3") {
		t.Errorf("%d errors counted, want the 3 files that do not parse", n)
	}
}

func TestCellUnmarshal(t *testing.T) {
	cases := []struct {
		in      string
		want    Cell
		wantErr bool
	}{
		{`"not measured"`, Cell{Text: "not measured"}, false},
		{`""`, Cell{}, false},
		{`3.1`, Cell{Text: "3.1", V: 3.1, HasV: true}, false},
		{`0`, Cell{Text: "0", V: 0, HasV: true}, false},
		{`-2`, Cell{Text: "-2", V: -2, HasV: true}, false},
		{` { "v": 3.1, "text": "3.1 s" } `, Cell{Text: "3.1 s", V: 3.1, HasV: true}, false},
		{`{"v": 1500}`, Cell{Text: "1500", V: 1500, HasV: true}, false}, // the number stands in for a missing text
		{`{"v": 0, "text": "none"}`, Cell{Text: "none", HasV: true}, false},
		{`{"text": "label only"}`, Cell{Text: "label only"}, false}, // no number: no bar
		{`{}`, Cell{}, false},
		{`null`, Cell{}, false},
		{`true`, Cell{}, true},
		{`[1]`, Cell{}, true},
		{`{"v": "3.1"}`, Cell{}, true},
		{`{"text": 3}`, Cell{}, true},
	}
	for _, c := range cases {
		var got Cell
		err := json.Unmarshal([]byte(c.in), &got)
		if (err != nil) != c.wantErr || (err == nil && got != c.want) {
			t.Errorf("cell %s = %+v, %v; want %+v, error %v", c.in, got, err, c.want, c.wantErr)
		}
	}
}

// Numbers a writer can get wrong (negative, zero, all equal, a max of zero)
// still draw bars that stay inside the width.
func TestChartsWithOddNumbers(t *testing.T) {
	r := &Renderer{}
	r.init()
	series := func(vals ...float64) *Chart {
		c := &Chart{Type: "bar", Unit: "s"}
		for i, v := range vals {
			c.Series = append(c.Series, struct {
				Label string  `json:"label"`
				Value float64 `json:"value"`
			}{fmt.Sprintf("row %d", i+1), v})
		}
		return c
	}
	const width = 40
	cases := []struct {
		name  string
		chart *Chart
		want  []string // each line starts with want[i] and ends with the value
		ends  []string
	}{
		{"bars scale to the largest", series(4, 2, 0), []string{"row 1 ████", "row 2 ████", "row 3  "}, []string{" 4s", " 2s", " 0s"}},
		{"all zero draws no bar", series(0, 0), []string{"row 1  ", "row 2  "}, []string{" 0s", " 0s"}},
		{"a negative value draws no bar", series(-3, 6), []string{"row 1  ", "row 2 ████"}, []string{" -3s", "  6s"}},
		{"no series", series(), []string{"no data"}, []string{"no data"}},
		{"sparkline of one value", &Chart{Type: "sparkline", Values: []float64{7}}, []string{"▁ 7"}, []string{"▁ 7"}},
		{"flat sparkline", &Chart{Type: "sparkline", Label: "load", Values: []float64{2, 2, 2}, Unit: "%"}, []string{"load ▁▁▁ 2%"}, []string{"2%"}},
		{"sparkline low to high", &Chart{Type: "sparkline", Values: []float64{-1, 0, 1}}, []string{"▁▅█ 1"}, []string{" 1"}},
		{"no values", &Chart{Type: "sparkline"}, []string{"no data"}, []string{"no data"}},
		{"gauge over its max is a full bar", &Chart{Type: "gauge", Label: "Disk", Value: 3, Max: 2, Unit: "T"}, []string{"Disk ████"}, []string{"█ 3/2 T 150%"}},
		{"gauge below zero is an empty bar", &Chart{Type: "gauge", Value: -1, Max: 2}, []string{"░░░░"}, []string{"░ -1/2 -50%"}},
		{"gauge without a max", &Chart{Type: "gauge", Value: 1}, []string{"░░░░"}, []string{"░ 1/0 0%"}},
	}
	for _, c := range cases {
		lines := r.chart(c.chart, width)
		if len(lines) != len(c.want) {
			t.Errorf("%s: %d lines, want %d: %q", c.name, len(lines), len(c.want), lines)
			continue
		}
		for i, l := range lines {
			l = ansi.Strip(l)
			if !strings.HasPrefix(l, c.want[i]) || !strings.HasSuffix(l, c.ends[i]) || ansi.StringWidth(l) > width {
				t.Errorf("%s: line %d is %q (%d cells), want %q … %q within %d", c.name, i+1, l, ansi.StringWidth(l), c.want[i], c.ends[i], width)
			}
		}
	}
	// more values than cells: the newest ones are kept
	if got := sparkline([]float64{9, 9, 9, 0, 1}, 2); got != "▁█" {
		t.Errorf("sparkline cut to 2 cells = %q, want the last two values", got)
	}
}

// Load, while a writer keeps replacing the files. Renamed over, as SPEC.md
// asks of writers, a reader never sees an error; written in place, it sees
// an error or the whole file, never a part of one taken for the board.
func TestLoadWhileRewritten(t *testing.T) {
	type content struct{ board, deck []byte }
	build := func(title string, n int) content {
		b := BoardFile{Title: title}
		d := Deck{ID: "live", Title: title, Round: 1}
		for i := range n {
			b.Steps = append(b.Steps, Step{Text: fmt.Sprintf("step %d of %s", i, title), State: "todo"})
			d.Items = append(d.Items, DeckItem{N: i + 1, Title: fmt.Sprintf("item %d", i), Kind: "confirm"})
		}
		bb, _ := json.Marshal(b)
		db, _ := json.Marshal(d)
		return content{bb, db}
	}
	sizes := map[string]int{"small": 1, "large": 600}
	versions := []content{build("small", sizes["small"]), build("large", sizes["large"])}

	for _, c := range []struct {
		name   string
		write  func(path string, data []byte) error
		mayErr bool
	}{
		{"renamed over", writeAtomic, false},
		{"written in place", func(p string, b []byte) error { return os.WriteFile(p, b, 0o644) }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			bp, dp, lp := filepath.Join(dir, "board.json"), filepath.Join(dir, "decisions", "live.json"), filepath.Join(dir, "log.jsonl")
			write(t, bp, string(versions[0].board))
			write(t, dp, string(versions[0].deck))
			write(t, lp, "")

			stop := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 1; ; i++ {
					select {
					case <-stop:
						return
					default:
					}
					v := versions[i%2]
					if err := c.write(bp, v.board); err != nil {
						t.Errorf("writer: %v", err)
						return
					}
					if err := c.write(dp, v.deck); err != nil {
						t.Errorf("writer: %v", err)
						return
					}
					if i > 200 { // enough appends: a log that grows for ever only slows every Load
						continue
					}
					if err := AppendJSON(lp, map[string]string{"ts": "2026-10-26T13:00:00Z", "text": fmt.Sprintf("entry %d", i)}); err != nil {
						t.Errorf("writer: %v", err)
						return
					}
				}
			}()
			defer wg.Wait()
			defer close(stop)

			boardErrs, lastLog := 0, 0
			for range 300 {
				s := Load(dir)
				if s.BoardErr != nil {
					boardErrs++
				} else if n, ok := sizes[s.Board.Title]; !ok || len(s.Board.Steps) != n {
					t.Fatalf("part of a board taken for the board: title %q with %d steps", s.Board.Title, len(s.Board.Steps))
				}
				if len(s.Decks) != 1 {
					t.Fatalf("%d decks, want the one file (temp files are not decks)", len(s.Decks))
				}
				if d := s.Decks[0]; d.Err != nil {
					boardErrs++
				} else if n, ok := sizes[d.Deck.Title]; !ok || len(d.Deck.Items) != n {
					t.Fatalf("part of a deck taken for the deck: title %q with %d items", d.Deck.Title, len(d.Deck.Items))
				}
				if !c.mayErr && boardErrs > 0 {
					t.Fatalf("a file renamed over was read broken: %v / %v", s.BoardErr, s.Decks[0].Err)
				}
				// log.jsonl is appended one whole line at a time: nothing is lost or broken
				if len(s.LogErrs) != 0 || len(s.Log) < lastLog {
					t.Fatalf("log went from %d entries to %d, errors %v", lastLog, len(s.Log), s.LogErrs)
				}
				lastLog = len(s.Log)
			}
			if lastLog == 0 {
				t.Error("the writer never ran: nothing was raced")
			}
		})
	}
}
