// Command ai-board renders Claude Code session boards. See SPEC.md.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MarioPayan/ai-board/internal/board"
)

const usage = `usage:
  ai-board [<session-id|dir>]                    watch and render
  ai-board --once [--width N] [--now RFC3339] [--expand] [--checks] [--agents] [--legend] [--deck ID] [<id>]
                                                 render one frame without color
  ai-board log [--kind K] <text>
  ai-board agent start <id> <name> [--expect MIN]
  ai-board agent stop <id> [--failed]
  ai-board init <title> [--step TEXT]... [--active N] [--state S] [--text T] [--force] [--dir D]
  ai-board title <text> [--dir D]
  ai-board step <index|text-prefix> <state> [--note T] [--link URL] [--dir D]
  ai-board step add <text> [--state S] [--dir D]
  ai-board step rename <index|text-prefix> <text> [--dir D]
  ai-board status <done|working|waiting|blocked> <text> [--dir D]
  ai-board pending add <text> [--link URL] [--dir D]
  ai-board pending rm <index|text> [--dir D]
  ai-board check [--hours N] [--dir D]           list stuck steps
  ai-board archive [--days N] [--dry-run]        move idle and old-format boards to .archive
  ai-board pr set <repo#n> [--title T] [--url U] [--state S] [--ci C] [--review R] [--dir D]
  ai-board pr rm <repo#n> [--dir D]
  ai-board run set <name> [--url U] [--cmd C] [--login HINT] [--dir D]
  ai-board run rm <name> [--dir D]
  ai-board answers wait <deck-id> [--round N] [--dir D]
                                                 block until the deck's answers exist, print them
  ai-board hook                                 read a hook payload on stdin
`

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "hook":
			_ = board.Hook(os.Stdin) // never fail the hook
			return
		case "log":
			exit(cmdLog(os.Args[2:]))
			return
		case "agent":
			exit(cmdAgent(os.Args[2:]))
			return
		case "init":
			exit(cmdInit(os.Args[2:]))
			return
		case "title":
			exit(cmdTitle(os.Args[2:]))
			return
		case "step":
			exit(cmdStep(os.Args[2:]))
			return
		case "status":
			exit(cmdStatus(os.Args[2:]))
			return
		case "pending":
			exit(cmdPending(os.Args[2:]))
			return
		case "pr":
			exit(cmdPR(os.Args[2:]))
			return
		case "run":
			exit(cmdRun(os.Args[2:]))
			return
		case "answers":
			exit(cmdAnswers(os.Args[2:], os.Stdout, time.Second))
			return
		case "archive":
			exit(cmdArchive(os.Args[2:], os.Stdout))
			return
		case "check":
			// a Stop hook calls it: exit 1 means stuck steps were printed;
			// its own errors go to stderr with exit 0, never read as problems
			n, err := cmdCheck(os.Args[2:], os.Stdout)
			if err != nil {
				fmt.Fprintln(os.Stderr, "ai-board check:", err)
			}
			if n > 0 {
				os.Exit(1)
			}
			return
		}
	}
	exit(cmdView(os.Args[1:], os.Stdout))
}

func exit(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "ai-board:", err)
		os.Exit(1)
	}
}

func cmdView(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("ai-board", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	once := fs.Bool("once", false, "render one frame and exit")
	width := fs.Int("width", 80, "width for --once")
	nowS := fs.String("now", "", "fixed clock (RFC 3339)")
	expand := fs.Bool("expand", false, "with --once, list every finished step")
	checks := fs.Bool("checks", false, "with --once, list passing checks too")
	agents := fs.Bool("agents", false, "with --once, list every agent")
	legend := fs.Bool("legend", false, "with --once, end with the legend line")
	deck := fs.String("deck", "", "with --once, render the deck view of this deck id")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 1 {
		return errors.New("too many arguments")
	}
	dir, name, err := resolve(fs.Arg(0))
	if err != nil {
		return err
	}
	now := time.Now()
	if *nowS != "" {
		if now, err = time.Parse(time.RFC3339, *nowS); err != nil {
			return fmt.Errorf("--now: %w", err)
		}
	}
	if *once {
		snap := board.Load(dir)
		up := board.ProbeAll(snap.Board.Running) // once, 2 s at most
		o := board.Options{Expand: *expand, AllChecks: *checks, AllAgents: *agents, Legend: *legend, Up: up, Live: board.LivePRs(board.PRBoardStore())}
		if *deck != "" {
			out, err := board.OnceDeck(snap, *deck, *width, now, o)
			if err != nil {
				return err
			}
			fmt.Fprint(stdout, out)
			return nil
		}
		fmt.Fprint(stdout, board.Once(snap, *width, now, o))
		return nil
	}
	return board.Run(dir, name)
}

// resolve turns an argument into a board directory: an existing path, a
// session id under ~/.claude/boards, or (empty) the newest board there.
func resolve(arg string) (dir, name string, err error) {
	if arg != "" && (strings.ContainsAny(arg, `/\`) || isDir(arg)) {
		abs, err := filepath.Abs(arg)
		return abs, filepath.Base(abs), err
	}
	if arg != "" {
		dir, err := board.SessionDir(arg)
		return dir, arg, err
	}
	root, err := board.BoardsRoot()
	if err != nil {
		return "", "", err
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		return "", "", fmt.Errorf("no boards: %w", err)
	}
	var best string
	var bestT time.Time
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.ModTime().After(bestT) {
			best, bestT = e.Name(), fi.ModTime()
		}
	}
	if best == "" {
		return "", "", errors.New("no boards in " + root)
	}
	return filepath.Join(root, best), best, nil
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func sessionDir() (string, error) {
	id := os.Getenv("CLAUDE_CODE_SESSION_ID")
	if id == "" {
		return "", errors.New("CLAUDE_CODE_SESSION_ID is not set")
	}
	dir, err := board.SessionDir(id)
	if err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0o755)
}

// takeFlag removes `--name V` / `--name=V` (or a bare boolean `--name`) from args.
func takeFlag(args []string, name string, hasValue bool) (rest []string, val string, found bool, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--"+name || a == "-"+name:
			found = true
			if hasValue {
				if i+1 >= len(args) {
					return nil, "", false, fmt.Errorf("--%s needs a value", name)
				}
				i++
				val = args[i]
			}
		case hasValue && (strings.HasPrefix(a, "--"+name+"=") || strings.HasPrefix(a, "-"+name+"=")):
			found, val = true, a[strings.IndexByte(a, '=')+1:]
		default:
			rest = append(rest, a)
		}
	}
	return rest, val, found, nil
}

func cmdLog(args []string) error {
	args, kind, _, err := takeFlag(args, "kind", true)
	if err != nil {
		return err
	}
	text := strings.TrimSpace(strings.Join(args, " "))
	if text == "" {
		return errors.New("usage: ai-board log [--kind K] <text>")
	}
	dir, err := sessionDir()
	if err != nil {
		return err
	}
	return board.AppendLog(dir, text, kind)
}

func cmdAgent(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	sub, args := args[0], args[1:]
	switch sub {
	case "start":
		args, exp, found, err := takeFlag(args, "expect", true)
		if err != nil {
			return err
		}
		var min float64
		if found {
			if min, err = strconv.ParseFloat(exp, 64); err != nil || min <= 0 {
				return fmt.Errorf("--expect: want minutes, got %q", exp)
			}
		}
		if len(args) < 2 {
			return errors.New("usage: ai-board agent start <id> <name> [--expect MIN]")
		}
		dir, err := sessionDir()
		if err != nil {
			return err
		}
		return board.AgentStart(dir, args[0], strings.Join(args[1:], " "), min)
	case "stop":
		args, _, failed, err := takeFlag(args, "failed", false)
		if err != nil {
			return err
		}
		if len(args) != 1 {
			return errors.New("usage: ai-board agent stop <id> [--failed]")
		}
		dir, err := sessionDir()
		if err != nil {
			return err
		}
		return board.AgentStop(dir, args[0], !failed)
	}
	return errors.New(usage)
}

// boardDir is dirFlag (created when missing) or, when empty,
// $CLAUDE_CODE_SESSION_ID's board.
func boardDir(dirFlag string) (string, error) {
	if dirFlag == "" {
		return sessionDir()
	}
	return dirFlag, os.MkdirAll(dirFlag, 0o755)
}

func cmdStep(args []string) error {
	args, dirFlag, _, err := takeFlag(args, "dir", true)
	if err != nil {
		return err
	}
	if len(args) > 0 && args[0] == "add" {
		args, state, found, err := takeFlag(args[1:], "state", true)
		if err != nil {
			return err
		}
		if !found {
			state = "todo"
		}
		text := strings.TrimSpace(strings.Join(args, " "))
		if text == "" {
			return errors.New("usage: ai-board step add <text> [--state S]")
		}
		dir, err := boardDir(dirFlag)
		if err != nil {
			return err
		}
		return board.AddStep(dir, text, state, time.Now())
	}
	if len(args) > 0 && args[0] == "rename" {
		text := strings.TrimSpace(strings.Join(args[min(2, len(args)):], " "))
		if len(args) < 3 || text == "" {
			return errors.New("usage: ai-board step rename <index|text-prefix> <text> [--dir D]")
		}
		dir, err := boardDir(dirFlag)
		if err != nil {
			return err
		}
		return board.RenameStep(dir, args[1], text)
	}
	args, note, hasNote, err := takeFlag(args, "note", true)
	if err != nil {
		return err
	}
	args, link, hasLink, err := takeFlag(args, "link", true)
	if err != nil {
		return err
	}
	if len(args) != 2 {
		return errors.New("usage: ai-board step <index|text-prefix> <state> [--note T] [--link URL]")
	}
	dir, err := boardDir(dirFlag)
	if err != nil {
		return err
	}
	return board.SetStep(dir, args[0], args[1], ptrIf(hasNote, note), ptrIf(hasLink, link), time.Now())
}

func cmdInit(args []string) error {
	const use = "usage: ai-board init <title> [--step TEXT]... [--active N] [--state S] [--text T] [--force] [--dir D]"
	args, steps, err := takeAll(args, "step")
	if err != nil {
		return err
	}
	args, _, force, _ := takeFlag(args, "force", false)
	args, fields, err := takeFields(args, "dir", "active", "state", "text")
	if err != nil {
		return err
	}
	title := strings.TrimSpace(strings.Join(args, " "))
	if title == "" {
		return errors.New(use)
	}
	active := 0
	if a, ok := fields["active"]; ok {
		if active, err = strconv.Atoi(a); err != nil || active < 1 {
			return fmt.Errorf("--active: want a step number, got %q", a)
		}
	}
	state, text := "working", "Starting"
	if v, ok := fields["state"]; ok {
		state = v
	}
	if v, ok := fields["text"]; ok {
		text = strings.TrimSpace(v)
	}
	dir, err := boardDir(fields["dir"])
	if err != nil {
		return err
	}
	return board.InitBoard(dir, title, steps, active, state, text, force, time.Now())
}

func cmdTitle(args []string) error {
	args, dirFlag, _, err := takeFlag(args, "dir", true)
	if err != nil {
		return err
	}
	title := strings.TrimSpace(strings.Join(args, " "))
	if title == "" {
		return errors.New("usage: ai-board title <text> [--dir D]")
	}
	dir, err := boardDir(dirFlag)
	if err != nil {
		return err
	}
	return board.SetTitle(dir, title)
}

func cmdStatus(args []string) error {
	args, dirFlag, _, err := takeFlag(args, "dir", true)
	if err != nil {
		return err
	}
	if len(args) < 2 {
		return errors.New("usage: ai-board status <done|working|waiting|blocked> <text> [--dir D]")
	}
	text := strings.TrimSpace(strings.Join(args[1:], " "))
	dir, err := boardDir(dirFlag)
	if err != nil {
		return err
	}
	return board.SetStatus(dir, args[0], text)
}

func cmdPending(args []string) error {
	const use = "usage: ai-board pending add <text> [--link URL] [--dir D]\n       ai-board pending rm <index|text> [--dir D]"
	args, fields, err := takeFields(args, "dir", "link")
	if err != nil {
		return err
	}
	if len(args) < 2 || (args[0] != "add" && args[0] != "rm") {
		return errors.New(use)
	}
	_, hasLink := fields["link"]
	if args[0] == "rm" && hasLink {
		return errors.New(use)
	}
	text := strings.TrimSpace(strings.Join(args[1:], " "))
	if text == "" {
		return errors.New(use)
	}
	dir, err := boardDir(fields["dir"])
	if err != nil {
		return err
	}
	if args[0] == "rm" {
		return board.RmPending(dir, text)
	}
	return board.AddPending(dir, text, fields["link"])
}

// takeAll removes every `--<name> V` from args and returns the values in order.
func takeAll(args []string, name string) (rest, vals []string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--"+name || a == "-"+name:
			if i+1 >= len(args) {
				return nil, nil, fmt.Errorf("--%s needs a value", name)
			}
			i++
			vals = append(vals, strings.TrimSpace(args[i]))
		case strings.HasPrefix(a, "--"+name+"=") || strings.HasPrefix(a, "-"+name+"="):
			vals = append(vals, strings.TrimSpace(a[strings.IndexByte(a, '=')+1:]))
		default:
			rest = append(rest, a)
		}
	}
	return rest, vals, nil
}

func ptrIf(ok bool, s string) *string {
	if !ok {
		return nil
	}
	return &s
}

// takeFields removes `--<name> V` for each name from args and returns the
// values given, keyed by name.
func takeFields(args []string, names ...string) ([]string, map[string]string, error) {
	fields := map[string]string{}
	for _, n := range names {
		var v string
		var found bool
		var err error
		if args, v, found, err = takeFlag(args, n, true); err != nil {
			return nil, nil, err
		}
		if found {
			fields[n] = v
		}
	}
	return args, fields, nil
}

func cmdPR(args []string) error {
	const use = "usage: ai-board pr set <repo#n> [--title T] [--url U] [--state S] [--ci C] [--review R] [--dir D]\n       ai-board pr rm <repo#n> [--dir D]"
	args, fields, err := takeFields(args, "dir", "title", "url", "state", "ci", "review")
	if err != nil {
		return err
	}
	dirFlag := fields["dir"]
	delete(fields, "dir")
	if len(args) != 2 || (args[0] != "set" && args[0] != "rm") || (args[0] == "rm" && len(fields) > 0) {
		return errors.New(use)
	}
	repo, n, err := board.ParsePRRef(args[1])
	if err != nil {
		return err
	}
	dir, err := boardDir(dirFlag)
	if err != nil {
		return err
	}
	if args[0] == "rm" {
		return board.RmPR(dir, repo, n)
	}
	return board.SetPR(dir, repo, n, fields)
}

func cmdRun(args []string) error {
	const use = "usage: ai-board run set <name> [--url U] [--cmd C] [--login HINT] [--dir D]\n       ai-board run rm <name> [--dir D]"
	args, fields, err := takeFields(args, "dir", "url", "cmd", "login")
	if err != nil {
		return err
	}
	dirFlag := fields["dir"]
	delete(fields, "dir")
	if len(args) < 2 || (args[0] != "set" && args[0] != "rm") || (args[0] == "rm" && len(fields) > 0) {
		return errors.New(use)
	}
	name := strings.Join(args[1:], " ")
	dir, err := boardDir(dirFlag)
	if err != nil {
		return err
	}
	if args[0] == "rm" {
		return board.RmRunning(dir, name)
	}
	return board.SetRunning(dir, name, fields)
}

func cmdArchive(args []string, stdout io.Writer) error {
	args, _, dry, _ := takeFlag(args, "dry-run", false)
	args, days, found, err := takeFlag(args, "days", true)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		return errors.New("usage: ai-board archive [--days N] [--dry-run]")
	}
	d := 7.0
	if found {
		if d, err = strconv.ParseFloat(days, 64); err != nil || d < 0 {
			return fmt.Errorf("--days: want a number of days, got %q", days)
		}
	}
	root, err := board.BoardsRoot()
	if err != nil {
		return err
	}
	lines, err := board.Archive(root, os.Getenv("CLAUDE_CODE_SESSION_ID"), time.Duration(d*24*float64(time.Hour)), time.Now(), dry)
	for _, l := range lines {
		fmt.Fprintln(stdout, l)
	}
	return err
}

// cmdCheck prints one line per stuck step (see board.StuckSteps). Without
// --dir and $CLAUDE_CODE_SESSION_ID it prints nothing. It returns the
// number of lines printed.
func cmdCheck(args []string, stdout io.Writer) (int, error) {
	args, dir, _, err := takeFlag(args, "dir", true)
	if err != nil {
		return 0, err
	}
	_, hours, found, err := takeFlag(args, "hours", true)
	if err != nil {
		return 0, err
	}
	h := 4.0
	if found {
		if h, err = strconv.ParseFloat(hours, 64); err != nil || h <= 0 {
			return 0, fmt.Errorf("--hours: want a positive number, got %q", hours)
		}
	}
	if dir == "" {
		id := os.Getenv("CLAUDE_CODE_SESSION_ID")
		if id == "" {
			return 0, nil
		}
		if dir, err = board.SessionDir(id); err != nil {
			return 0, err
		}
	}
	lines := board.StuckSteps(board.Load(dir), time.Now(), time.Duration(h*float64(time.Hour)))
	for _, l := range lines {
		fmt.Fprintln(stdout, l)
	}
	return len(lines), nil
}

// cmdAnswers is `answers wait`: it polls every `every` until
// answers/<id>-r<round>.txt exists in the board directory and prints it.
// Without --round the round is the deck file's (decisions/<id>.json), or 1.
func cmdAnswers(args []string, stdout io.Writer, every time.Duration) error {
	const use = "usage: ai-board answers wait <deck-id> [--round N] [--dir D]"
	args, fields, err := takeFields(args, "dir", "round")
	if err != nil {
		return err
	}
	if len(args) != 2 || args[0] != "wait" {
		return errors.New(use)
	}
	id := args[1]
	if strings.ContainsAny(id, `/\`) || id == "" || id == "." || id == ".." {
		return fmt.Errorf("invalid deck id %q", id)
	}
	dir, err := boardDir(fields["dir"])
	if err != nil {
		return err
	}
	round := 0
	if r, ok := fields["round"]; ok {
		if round, err = strconv.Atoi(r); err != nil || round < 1 {
			return fmt.Errorf("--round: want a positive number, got %q", r)
		}
	}
	for {
		r := round
		if r == 0 {
			r = board.DeckRound(dir, id)
		}
		if b, err := os.ReadFile(board.AnswerBase(dir, id, r) + ".txt"); err == nil {
			fmt.Fprintln(stdout, strings.TrimRight(string(b), "\n"))
			return nil
		}
		time.Sleep(every)
	}
}
