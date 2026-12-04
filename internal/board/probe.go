package board

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// probeClient gives every probe 2 s, redirects included.
var probeClient = &http.Client{Timeout: 2 * time.Second}

// Probe reports whether url answers: a HEAD (a GET when HEAD gets 405)
// with any status below 500.
func Probe(url string) bool {
	resp, err := probeClient.Head(url)
	if err == nil && resp.StatusCode == http.StatusMethodNotAllowed {
		resp.Body.Close()
		resp, err = probeClient.Get(url)
	}
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode < 500
}

// ProbeAll probes every http(s) url of rs in parallel. The result maps url
// to up; other urls are left out (not probed).
func ProbeAll(rs []Running) map[string]bool {
	out := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, r := range rs {
		if !strings.HasPrefix(r.URL, "http://") && !strings.HasPrefix(r.URL, "https://") {
			continue
		}
		wg.Add(1)
		go func(url string) {
			defer wg.Done()
			up := Probe(url)
			mu.Lock()
			out[url] = up
			mu.Unlock()
		}(r.URL)
	}
	wg.Wait()
	return out
}

// prBoardPR is the part of a PR in pr-board's store the board reads.
type prBoardPR struct {
	Repo           string                   `json:"repo"`
	Number         int                      `json:"number"`
	URL            string                   `json:"url"`
	Draft          bool                     `json:"draft"`
	State          string                   `json:"state"` // OPEN, MERGED, CLOSED
	ReviewDecision string                   `json:"review_decision"`
	Reviews        []struct{ State string } `json:"reviews"`
	Requests       []string                 `json:"requests"`
	ChecksTotal    int                      `json:"checks_total"`
	ChecksFailing  []string                 `json:"checks_failing"`
	ChecksPending  int                      `json:"checks_pending"`
}

// PRBoardStore is where pr-board keeps the PRs it last collected
// ($PR_BOARD_STORE overrides it).
func PRBoardStore() string {
	if p := os.Getenv("PR_BOARD_STORE"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "pr-board", "prs.json")
}

// LivePRs reads pr-board's store at path and maps `repo#n` to its url,
// state, CI and review in the board's words, using pr-board's own lights:
// changes requested beats approved, a requested reviewer is pending, no
// checks is no CI. It never calls GitHub; a missing or broken store is nil.
func LivePRs(path string) map[string]PR {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var st struct{ PRs []prBoardPR }
	if json.Unmarshal(b, &st) != nil {
		return nil
	}
	out := make(map[string]PR, len(st.PRs))
	for _, p := range st.PRs {
		l := PR{Repo: p.Repo, N: p.Number, URL: p.URL, State: strings.ToLower(p.State)}
		if p.State == "OPEN" && p.Draft {
			l.State = "draft"
		}
		switch {
		case len(p.ChecksFailing) > 0:
			l.CI = "fail"
		case p.ChecksPending > 0:
			l.CI = "pending"
		case p.ChecksTotal > 0:
			l.CI = "pass"
		}
		has := func(s string) bool {
			return slices.ContainsFunc(p.Reviews, func(r struct{ State string }) bool { return r.State == s })
		}
		switch {
		case p.ReviewDecision == "CHANGES_REQUESTED" || has("CHANGES_REQUESTED"):
			l.Review = "changes"
		case p.ReviewDecision == "APPROVED" || p.ReviewDecision == "" && has("APPROVED"):
			l.Review = "approved"
		case len(p.Requests) > 0:
			l.Review = "pending"
		}
		out[fmt.Sprintf("%s#%d", p.Repo, p.Number)] = l
	}
	return out
}
