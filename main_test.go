package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

// Tests must not read the real ~/.config/claudia.
func TestMain(m *testing.M) {
	// A test that starts claudia can spawn its watcher as os.Executable() watch,
	// which here is this test binary: it would rerun every test, spawning more.
	if len(os.Args) > 1 && os.Args[1] == "watch" {
		os.Exit(0)
	}
	dir, _ := os.MkdirTemp("", "claudia-test")
	os.Setenv("XDG_CONFIG_HOME", dir)
	os.Setenv("XDG_STATE_HOME", dir)
	os.Setenv("CLAUDIA_GITLAB_HOST", "gitlab.example.com")
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func stdout(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	f()
	w.Close()
	return <-done
}

func TestCtlHelp(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"-h"}, {"--help"}} {
		var err error
		if out := stdout(t, func() { err = ctl(args) }); out != ctlHelp || err != nil {
			t.Errorf("%v: %q %v", args, out, err)
		}
	}
}

func TestCtlUnknown(t *testing.T) {
	err := ctl([]string{"frobnicate"})
	if err == nil || !strings.HasPrefix(err.Error(), `unknown command "frobnicate"`) || !strings.Contains(err.Error(), "dismiss --here") {
		t.Errorf("got %v", err)
	}
}

func TestPrintJSON(t *testing.T) {
	out := stdout(t, func() {
		if err := printJSON(map[string]any{"id": "mr:1", "n": 2}); err != nil {
			t.Error(err)
		}
	})
	if out != "{\n  \"id\": \"mr:1\",\n  \"n\": 2\n}\n" {
		t.Errorf("got %q", out)
	}
}

func TestVersion(t *testing.T) {
	// Test binaries carry neither a module version nor vcs stamps.
	if v := version(); v != "unknown (local build)" {
		t.Errorf("got %q", v)
	}
}

func TestLaunchOpts(t *testing.T) {
	prompt := "Fix \"it\" in `claudia`,\n'please'\n```\nx := `y`\n```\n"
	file := t.TempDir() + "/prompt.md"
	os.WriteFile(file, []byte(prompt), 0o644)
	o, err := launchOpts([]string{"--dir", "/code/x", "--name", "x: fix", "--prompt-file", file, "--go"})
	if err != nil || o.Dir != "/code/x" || o.Name != "x: fix" || o.Prompt != prompt || !o.Go {
		t.Errorf("from a file: %+v %v", o, err)
	}
	old := ctlStdin
	defer func() { ctlStdin = old }()
	ctlStdin = strings.NewReader(prompt)
	if o, err := launchOpts([]string{"--dir", "/code/x", "--prompt-file", "-"}); err != nil || o.Prompt != prompt || o.Go {
		t.Errorf("from stdin: %+v %v", o, err)
	}
	if o, err := launchOpts([]string{"--dir", "/code/x"}); err != nil || o.Prompt != "" {
		t.Errorf("no prompt: %+v %v", o, err)
	}
	if _, err := launchOpts([]string{"--dir", "/code/x", "--prompt-file", file + ".missing"}); err == nil || !strings.Contains(err.Error(), "can't read the prompt") {
		t.Errorf("missing prompt file: %v", err)
	}
	for _, bad := range [][]string{nil, {"--name", "x"}, {"--dir", "/x", "extra"}, {"--dir", "/x", "--dangerously-skip-permissions"}, {"--dir", "/x", "--permission-mode", "bypassPermissions"}} {
		if _, err := launchOpts(bad); err == nil || !strings.Contains(err.Error(), "usage: claudia ctl launch") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if err := ctl([]string{"launch", "--dir", t.TempDir() + "/nope"}); err == nil || !strings.Contains(err.Error(), "no directory") {
		t.Errorf("missing dir through ctl: %v", err)
	}
}
