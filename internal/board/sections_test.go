package board

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestProbe(t *testing.T) {
	var methods []string
	handler := func(status int, headOK bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			methods = append(methods, r.Method)
			if r.Method == http.MethodHead && !headOK {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.WriteHeader(status)
		}
	}
	up := httptest.NewServer(handler(http.StatusUnauthorized, true)) // a login wall is up
	defer up.Close()
	noHead := httptest.NewServer(handler(http.StatusOK, false))
	defer noHead.Close()
	noHeadDown := httptest.NewServer(handler(http.StatusBadGateway, false))
	defer noHeadDown.Close()
	broken := httptest.NewServer(handler(http.StatusInternalServerError, true))
	defer broken.Close()
	dead := httptest.NewServer(handler(http.StatusOK, true))
	dead.Close() // nothing listens there any more

	cases := []struct {
		url     string
		want    bool
		methods string
	}{
		{up.URL, true, "HEAD"},
		{noHead.URL, true, "HEAD GET"},
		{noHeadDown.URL, false, "HEAD GET"},
		{broken.URL, false, "HEAD"},
		{dead.URL, false, ""},
	}
	for _, c := range cases {
		methods = nil
		if got := Probe(c.url); got != c.want || strings.Join(methods, " ") != c.methods {
			t.Errorf("Probe(%s) = %v via %v, want %v via %s", c.url, got, methods, c.want, c.methods)
		}
	}
	got := ProbeAll([]Running{{Name: "a", URL: up.URL}, {Name: "b", URL: dead.URL}, {Name: "c", URL: "tcp://x"}, {Name: "d"}})
	if len(got) != 2 || !got[up.URL] || got[dead.URL] {
		t.Errorf("ProbeAll = %v, want only the http urls, a up and b down", got)
	}
}

func TestRunningRender(t *testing.T) {
	s := &Snapshot{Board: BoardFile{Running: []Running{
		{Name: "web", URL: "http://localhost:3000/a/very/long/path/that/will/not/fit", Login: "user in 1Password: Foo"},
		{Name: "api", URL: "http://localhost:8080"},
		{Name: "job"},
	}}}
	r := &Renderer{Options: Options{Up: map[string]bool{"http://localhost:3000/a/very/long/path/that/will/not/fit": true, "http://localhost:8080": false}}}
	r.init()
	rows := r.running(s, 60).lines
	want := []string{
		"✅ web  http://localhost:3000/a/ver…  user in 1Password: Foo", // exactly 60 cells
		"❌ api  http://localhost:8080",
		"?  job",
	}
	if strings.Join(rows, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(rows, "\n"), strings.Join(want, "\n"))
	}
	cr := &Renderer{Color: true}
	cr.init()
	if got := cr.running(s, 60).lines[1]; !strings.Contains(got, ansi.SetHyperlink("http://localhost:8080")) {
		t.Errorf("color row has no hyperlink: %q", got)
	}
}

// The live viewer shows ? until a probe answers, then the result.
func TestModelProbe(t *testing.T) {
	m := &model{r: &Renderer{}, snap: &Snapshot{Board: BoardFile{Running: []Running{{Name: "web", URL: "http://x"}}}}, vp: viewport.New(80, 20)}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	if v := ansi.Strip(m.View()); !strings.Contains(v, "?  web") {
		t.Fatalf("before a probe:\n%s", v)
	}
	_, cmd := m.Update(probeMsg{up: map[string]bool{"http://x": true}})
	if v := ansi.Strip(m.View()); !strings.Contains(v, "✅ web") || cmd == nil {
		t.Errorf("after a probe (and a next one scheduled):\n%s", v)
	}
}

func TestPRsRender(t *testing.T) {
	s := &Snapshot{Board: BoardFile{PRs: []PR{
		{Repo: "kazemu/board", N: 12, Title: "a very long title that cannot fit in a narrow pane at all", URL: "https://gh/12", CI: "fail", Review: "changes"},
		{Repo: "r", N: 3, Title: "short", State: "closed"},
	}}}
	r := &Renderer{}
	r.init()
	rows := r.prs(s, 50).lines
	if len(rows) != 2 || ansi.StringWidth(rows[0]) != 50 || !strings.HasPrefix(rows[0], "kazemu/board#12 a very") ||
		!strings.HasSuffix(rows[0], "…         ❌ 👎 ↗") || strings.Contains(rows[0], "https://gh/12") {
		t.Errorf("rows:\n%s", strings.Join(rows, "\n"))
	}
	// the right columns align: row 2's state word starts where row 1's
	// (empty) state column does, 14 cells from the edge
	if want := "r#3 short" + strings.Repeat(" ", 50-14-9) + "closed"; rows[1] != want {
		t.Errorf("row 2 = %q, want %q", rows[1], want)
	}
	cr := &Renderer{Color: true}
	cr.init()
	if got := cr.prs(s, 50).lines[0]; !strings.Contains(got, ansi.SetHyperlink("https://gh/12")) {
		t.Errorf("color row has no hyperlink: %q", got)
	}
	if strings.Contains(Once(&Snapshot{}, 80, time.Now(), Options{}), "PRs") {
		t.Error("PRs heading without PRs")
	}
}

// A PR the writer gave only as owner/name#n links to GitHub, and pr-board's
// store overrides its state, CI and review with pr-board's own lights.
func TestPRsLive(t *testing.T) {
	store := filepath.Join(t.TempDir(), "prs.json")
	os.WriteFile(store, []byte(`{"prs":[
		{"repo":"o/a","number":1,"url":"https://github.com/o/a/pull/1","state":"OPEN","draft":true,"checks_total":3,"checks_pending":1,"requests":["x"]},
		{"repo":"o/a","number":2,"state":"OPEN","checks_total":2,"checks_failing":["lint"],"review_decision":"APPROVED","reviews":[{"state":"CHANGES_REQUESTED"}]},
		{"repo":"o/a","number":3,"state":"MERGED","reviews":[{"state":"APPROVED"}]}]}`), 0o644)
	live := LivePRs(store)
	want := map[int]PR{
		1: {Repo: "o/a", N: 1, URL: "https://github.com/o/a/pull/1", State: "draft", CI: "pending", Review: "pending"},
		2: {Repo: "o/a", N: 2, State: "open", CI: "fail", Review: "changes"},
		3: {Repo: "o/a", N: 3, State: "merged", Review: "approved"},
	}
	for n, w := range want {
		if got := live[fmt.Sprintf("o/a#%d", n)]; got != w {
			t.Errorf("#%d = %+v, want %+v", n, got, w)
		}
	}
	if LivePRs(filepath.Join(t.TempDir(), "none.json")) != nil {
		t.Error("missing store should be nil")
	}
	r := &Renderer{Color: true, Options: Options{Live: live}}
	r.init()
	rows := r.prs(&Snapshot{Board: BoardFile{PRs: []PR{{Repo: "o/a", N: 2, State: "merged"}, {Repo: "o/b", N: 9}}}}, 60).lines
	if !strings.Contains(rows[0], ansi.SetHyperlink("https://github.com/o/a/pull/2")) || !strings.Contains(ansi.Strip(rows[0]), "❌ 👎 ↗") || strings.Contains(ansi.Strip(rows[0]), "merged") {
		t.Errorf("live row: %q", rows[0])
	}
	if !strings.Contains(rows[1], ansi.SetHyperlink("https://github.com/o/b/pull/9")) {
		t.Errorf("unknown PR not linked: %q", rows[1])
	}
}
