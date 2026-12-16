package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/MartyJRE/claudia/internal/ui"
)

const ctlHelp = `claudia ctl: operate claudia from a shell, e.g. from inside a Claude session.

  here                 JSON: this session's MRs, ticket and inbox items (found via $TMUX_PANE)
  inbox                JSON: every inbox item; "this_session" marks the ones about this session
  dismiss --here       snooze this session's inbox items until they change
  dismiss <id>...      snooze the given inbox items (ids from "inbox" or "here")
  step done|ask|failed "<text>"
                       report how this session's workflow step went, or what it asks the user
  flow [status]        JSON: where each ticket stands in its workflow
  flow pause|resume    hold automatic workflow steps, or let them start again
  home [--close]       switch the terminal back to claudia; --close also ends this session
  launch --dir <path> [--name <name>] [--prompt-file <path>|-] [--go]
                       open a new claudia session in <path> with the prompt from a file or
                       stdin ("-"), in the background unless --go; prints JSON. Only when the
                       user asks for it; a session launched this way can't launch more
  report "<text>"      from a session started with launch: tell the session that launched
                       it how it went (claudia's inbox and that session's "here")
`

func ctl(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(ctlHelp)
		return nil
	}
	switch args[0] {
	case "here":
		m := ui.Headless()
		r, ok := m.CurrentSession()
		if !ok {
			return errors.New("not inside a Claude session that claudia can see (needs tmux)")
		}
		return printJSON(m.CtlHere(r))
	case "inbox":
		m := ui.Headless()
		sid := ""
		if r, ok := m.CurrentSession(); ok {
			sid = r.ID
		}
		return printJSON(m.CtlInbox(sid))
	case "dismiss":
		m := ui.Headless()
		ids := args[1:]
		if len(ids) == 1 && ids[0] == "--here" {
			r, ok := m.CurrentSession()
			if !ok {
				return errors.New("not inside a Claude session that claudia can see (needs tmux)")
			}
			ids = nil
			for _, it := range m.CtlInbox(r.ID) {
				if it.ThisSession && !it.Snoozed {
					ids = append(ids, it.ID)
				}
			}
		}
		if len(ids) == 0 {
			fmt.Println("nothing to dismiss")
			return nil
		}
		fmt.Printf("snoozed %d item(s)\n", m.Snooze(ids))
		return nil
	case "step":
		if len(args) < 2 {
			return errors.New("usage: claudia ctl step done|ask|failed \"<text>\"")
		}
		return ui.ReportStep(args[1], strings.Join(args[2:], " "))
	case "flow":
		switch {
		case len(args) == 1 || args[1] == "status":
			return printJSON(ui.Headless().CtlFlows())
		case args[1] == "pause" || args[1] == "resume":
			return ui.PauseFlows(args[1] == "pause")
		}
		return errors.New("usage: claudia ctl flow [status|pause|resume]")
	case "home":
		if err := ui.Home(); err != nil {
			home() // claudia isn't running yet: start it and switch
		}
		if len(args) > 1 && args[1] == "--close" {
			// Kill the pane a moment later so this command can return first.
			pane := os.Getenv("TMUX_PANE")
			if pane != "" {
				return execCommand("tmux", "run-shell", "-b", "sleep 1; tmux kill-pane -t '"+pane+"'").Run()
			}
		}
		return nil
	case "report":
		if err := ui.Report(strings.Join(args[1:], " ")); err != nil {
			return err
		}
		fmt.Println("reported")
		return nil
	case "launch":
		o, err := launchOpts(args[1:])
		if err != nil {
			return err
		}
		out, err := ui.Launch(o)
		if err != nil {
			return err
		}
		return printJSON(out)
	}
	return fmt.Errorf("unknown command %q\n\n%s", args[0], ctlHelp)
}

var ctlStdin io.Reader = os.Stdin

func launchOpts(args []string) (ui.LaunchOpts, error) {
	fs := flag.NewFlagSet("launch", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var o ui.LaunchOpts
	var promptFile string
	fs.StringVar(&o.Dir, "dir", "", "")
	fs.StringVar(&o.Name, "name", "", "")
	fs.StringVar(&promptFile, "prompt-file", "", "")
	fs.BoolVar(&o.Go, "go", false, "")
	usage := errors.New("usage: claudia ctl launch --dir <path> [--name <name>] [--prompt-file <path>|-] [--go]")
	if err := fs.Parse(args); err != nil {
		return o, fmt.Errorf("%v\n%w", err, usage)
	}
	if o.Dir == "" || fs.NArg() > 0 {
		return o, usage
	}
	var b []byte
	var err error
	switch promptFile {
	case "":
	case "-":
		b, err = io.ReadAll(ctlStdin)
	default:
		b, err = os.ReadFile(promptFile)
	}
	if err != nil {
		return o, fmt.Errorf("can't read the prompt: %w", err)
	}
	o.Prompt = string(b)
	return o, nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
