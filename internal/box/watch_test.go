package box

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Entries as Claude Code writes them, shortened.
const (
	logUser     = `{"type":"user","message":{"content":"hi"}}`
	logGoal     = `{"type":"attachment","attachment":{"type":"goal_status","met":false,"sentinel":true,"condition":"G"}}`
	logNotYet   = `{"type":"attachment","attachment":{"type":"goal_status","met":false,"condition":"G","reason":"no"}}`
	logMet      = `{"type":"attachment","attachment":{"type":"goal_status","met":true,"condition":"G","reason":"R"}}`
	logCleared  = `{"type":"attachment","attachment":{"type":"goal_status","met":true,"sentinel":true,"condition":"G"}}`
	logTool     = `{"type":"assistant","message":{"stop_reason":"tool_use","content":[{"type":"tool_use"}]}}`
	logEnd      = `{"type":"assistant","message":{"stop_reason":"end_turn","content":[{"type":"text","text":"Bye"}]}}`
	logError    = `{"type":"assistant","isApiErrorMessage":true,"message":{"stop_reason":"stop_sequence","content":[{"type":"text","text":"401"}]}}`
	logSubagent = `{"type":"assistant","isSidechain":true,"message":{"stop_reason":"end_turn","content":[]}}`
)

func TestWatchScript(t *testing.T) {
	for _, tt := range []struct {
		name        string
		before, now []string // log entries before and after the start
		want        string
	}{
		{"nothing yet", nil, nil, ""},
		{"goal met", nil, []string{logUser, logGoal, logTool, logNotYet, logEnd, logMet}, "goal met"},
		{"cleared after an error", nil, []string{logUser, logGoal, logError, logCleared}, "goal stopped:failed:401"},
		{"goal not met", nil, []string{logUser, logGoal, logEnd, logNotYet}, "goal stopped:Bye"},
		{"finished without a goal", nil, []string{logUser, logEnd}, "stopped:Bye"},
		{"long command", nil, []string{logUser, logTool}, ""},
		{"only a subagent finished", nil, []string{logUser, logTool, logSubagent}, ""},
		{"working again", nil, []string{logEnd, logUser}, ""},
		{"all is old", []string{logUser, logGoal, logEnd, logMet}, nil, "goal:old met:old"},
		{"new after old", []string{logUser, logEnd}, []string{logUser, logEnd}, "stopped:Bye"},
		{"broken line", nil, []string{"{oops", logEnd}, "stopped:Bye"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			folder := t.TempDir()
			log := filepath.Join(folder, "session.jsonl")
			add := func(lines []string) {
				file, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				for _, line := range lines {
					file.WriteString(line + "\n")
				}
			}
			if tt.before != nil {
				add(tt.before)
			}
			cmd := exec.Command("python3", "-u", "-", folder, "0.4")
			cmd.Stdin = strings.NewReader(watchScript)
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stderr = os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			time.Sleep(600 * time.Millisecond)
			add(tt.now)
			time.AfterFunc(1200*time.Millisecond, func() { cmd.Process.Kill() })
			var got []string
			for lines := bufio.NewScanner(out); lines.Scan(); {
				var e event
				if err := json.Unmarshal(lines.Bytes(), &e); err != nil {
					t.Fatal(err)
				}
				name := e.Event
				if e.Old {
					name += ":old"
				}
				if e.Failed {
					name += ":failed"
				}
				if e.Event == "stopped" {
					name += ":" + e.Text
				}
				got = append(got, name)
			}
			cmd.Wait()
			if s := strings.Join(got, " "); s != tt.want {
				t.Errorf("events = %q, want %q", s, tt.want)
			}
		})
	}
}

func TestHandle(t *testing.T) {
	setup(t)
	b, err := Create("snake", Options{CPUs: 1, RAM: 1, Instructions: "Build it", Win: "Tests pass"})
	if err != nil {
		t.Fatal(err)
	}
	if goal := b.Goal(); goal == nil || goal.Met || goal.Text != "Tests pass" {
		t.Errorf("a new box shows its win condition as open: %+v", goal)
	}
	full := "Build it\n\nDone when: Tests pass"
	for _, tt := range []struct {
		e                 event
		title, body, goal string
	}{
		{event{Event: "goal", Goal: full}, "", "", "[ ] Tests pass"},
		{event{Event: "stopped", Text: "I am stuck"}, "snake: Claude stopped, the win condition is not met", "I am stuck", "[ ] Tests pass"},
		{event{Event: "stopped", Text: "x", Watched: true}, "", "", "[ ] Tests pass"},
		{event{Event: "stopped", Text: "401", Failed: true}, "snake: Claude stopped with an error", "401", "[ ] Tests pass"},
		{event{Event: "met", Goal: full, Old: true}, "", "", "[x] Tests pass"},
		{event{Event: "met", Goal: full}, "snake: win condition met", "Tests pass\n" + b.Outbox(), "[x] Tests pass"},
		{event{Event: "stopped", Text: "Bye"}, "snake: Claude is finished", "Bye\n" + b.Outbox(), "[x] Tests pass"},
		{event{Event: "goal", Goal: "Another\none \x1b[2J"}, "", "", "[ ] Another one [2J"},
		{event{Event: "alive"}, "", "", "[ ] Another one [2J"},
	} {
		title, body, err := b.handle(tt.e)
		goal := "[ ] "
		if b.Goal().Met {
			goal = "[x] "
		}
		goal += b.Goal().Text
		if title != tt.title || body != tt.body || goal != tt.goal || err != nil {
			t.Errorf("%+v: got %q, %q, %q, %v", tt.e, title, body, goal, err)
		}
	}
}

func TestNotifyIsSafe(t *testing.T) {
	setup(t)
	bin, _, _ := strings.Cut(os.Getenv("PATH"), ":")
	write(t, filepath.Join(bin, "notify-send"), "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$FAKE/notes\"\n", 0o755)
	if err := notify("box: done", `--help <a href="x">click</a>`); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(fake("notes")), "\n")
	if i := slices.Index(lines, "--"); i < 0 || !slices.Equal(lines[i+1:], []string{"box: done", "--help &lt;a href=&#34;x&#34;&gt;click&lt;/a&gt;"}) {
		t.Errorf("notify-send got %q", lines)
	}
}

func TestTask(t *testing.T) {
	setup(t)
	for _, tt := range []struct{ start, win, want string }{
		{"", "", ""},
		{"Build it", "", "Build it"},
		{"", "Tests pass", "/goal Tests pass"},
		{"Build it", "Tests pass", "/goal Build it\n\nDone when: Tests pass"},
	} {
		if got := (&Box{Instructions: tt.start, Win: tt.win}).task(); got != tt.want {
			t.Errorf("task = %q, want %q", got, tt.want)
		}
	}
	if _, err := Create("long", Options{CPUs: 1, RAM: 1, Win: strings.Repeat("x", 4001)}); err == nil || exists(filepath.Join(Home(), "long")) {
		t.Errorf("err = %v, want a complaint about the length and no box", err)
	}
	b, err := Create("go", Options{CPUs: 1, RAM: 1, Instructions: `It's "$HOME"`, Win: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveToken(testToken); err != nil {
		t.Fatal(err)
	}
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	if err := b.StartTask(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fake("ssh-input"), bashQuote("/goal It's \"$HOME\"\n\nDone when: ok")) {
		t.Error("the box did not get its task")
	}
	if !strings.Contains(fake("self"), "watch go") {
		t.Error("nobody watches the box")
	}
}
