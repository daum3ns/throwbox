package box

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTokens(t *testing.T) {
	for text, want := range map[string]int{
		"500k": 500_000, "2M": 2_000_000, "1.5m": 1_500_000, "20000": 20_000, "off": 0, " 1K ": 1000,
		"0": -1, "-5k": -1, "": -1, "k": -1, "NaN": -1, "inf": -1, "1e99": -1, "lots": -1,
	} {
		got, err := ParseTokens(text)
		if err != nil {
			got = -1
		}
		if got != want {
			t.Errorf("ParseTokens(%q) = %d, want %d", text, got, want)
		}
	}
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1k", 182_400: "182k", 999_700: "1M", 1_210_000: "1.21M", 20_000_000: "20M"} {
		if got := FormatTokens(n); got != want {
			t.Errorf("FormatTokens(%d) = %s, want %s", n, got, want)
		}
	}
}

func TestUsageUsesTheLocalDay(t *testing.T) {
	zurich := time.FixedZone("summer", 2*60*60)
	now := time.Date(2026, 7, 10, 1, 30, 0, 0, zurich) // still the 9th in UTC
	u := Usage{"2026-07-09T21": 1, "2026-07-09T22": 10, "2026-07-09T23": 100, "2026-07-03T21": 1000, "2026-07-03T22": 10000, "bad": 7}
	if got := u.Since(Midnight(now, 0)); got != 110 {
		t.Errorf("today = %d, want 110", got)
	}
	if got := u.Since(Midnight(now, 6)); got != 10111 {
		t.Errorf("7 days = %d, want 10111", got)
	}
	if got := u.Total(); got != 11111 {
		t.Errorf("total = %d", got)
	}
}

func TestAddUsage(t *testing.T) {
	setup(t)
	b := create(t, "usage")
	for _, reported := range []Usage{{"2026-07-09T21": 50}, {"2026-07-09T21": 20, "2026-07-09T22": 5, "../x": 9}} {
		if err := b.addUsage(reported); err != nil {
			t.Fatal(err)
		}
	}
	if u := b.Usage(); len(u) != 2 || u["2026-07-09T21"] != 50 || u["2026-07-09T22"] != 5 {
		t.Errorf("usage = %v, want the highest numbers", u)
	}
}

// The script in the box counts every message once, also those of subagents.
func TestCountTokens(t *testing.T) {
	root := t.TempDir()
	message := func(id, hour string, input, write, read, output int) string {
		line, _ := json.Marshal(map[string]any{"type": "assistant", "timestamp": "2026-12-28T" + hour + ":05:00.1Z",
			"message": map[string]any{"id": id, "stop_reason": "tool_use", "usage": map[string]int{"input_tokens": input,
				"cache_creation_input_tokens": write, "cache_read_input_tokens": read, "output_tokens": output}}})
		return string(line) + "\n"
	}
	for path, content := range map[string]string{
		"main/a.jsonl": message("m1", "21", 1, 100, 1000, 5) + message("m1", "21", 1, 100, 1000, 20) + // the same message, longer
			message("m2", "22", 0, 0, 0, 7) + `{"type":"user"}` + "\n",
		"main/a/subagents/b.jsonl": message("m3", "22", 0, 0, 0, 30),
		"other/c.jsonl":            message("m1", "21", 1, 100, 1000, 20), // copied by a resumed session
	} {
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, path, content, 0o600)
	}
	cmd := exec.Command("python3", "-u", "-", filepath.Join(root, "main"), "1")
	cmd.Stdin = strings.NewReader(watchScript)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var e event
	err = json.NewDecoder(out).Decode(&e)
	cmd.Process.Kill()
	cmd.Wait()
	if err != nil || e.Event != "usage" || len(e.Usage) != 2 || e.Usage["2026-12-28T21"] != 221 || e.Usage["2026-12-28T22"] != 37 {
		t.Errorf("event = %+v, %v", e, err)
	}
}

func TestBudget(t *testing.T) {
	setup(t)
	now := time.Now()
	hour := now.UTC().Format(hourFormat)
	a, b := create(t, "a"), create(t, "b")
	a.addUsage(Usage{hour: 600})
	b.addUsage(Usage{hour: 300})
	for _, tt := range []struct {
		own, all, used, limit int
		reached, near         bool
	}{
		{0, 0, 600, 0, false, false},
		{1000, 0, 600, 1000, false, false},
		{700, 0, 600, 700, false, true},
		{600, 0, 600, 600, true, true},
		{0, 1000, 900, 1000, false, true},
		{0, 900, 900, 900, true, true},
		{10000, 900, 900, 900, true, true}, // the tighter one counts
		{500, 10000, 600, 500, true, true},
	} {
		a.Limit = tt.own
		if err := SetLimitForAll(tt.all); err != nil {
			t.Fatal(err)
		}
		got, err := a.Budget(now)
		if err != nil || got.Used != tt.used || got.Limit != tt.limit || got.Reached() != tt.reached || got.Near() != tt.near {
			t.Errorf("%+v: got %+v, %v", tt, got, err)
		}
	}
}

func TestNoStartAtTheLimit(t *testing.T) {
	setup(t)
	b := create(t, "full")
	b.addUsage(Usage{time.Now().UTC().Format(hourFormat): 100})
	if err := b.SetLimit(100); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Start(); err == nil || !strings.Contains(err.Error(), "throwbox limit") || isOn(t, b) {
		t.Errorf("err = %v, want a hint to raise the limit", err)
	}
	if err := b.SetLimit(200); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Start(); err != nil {
		t.Errorf("after raising the limit: %v", err)
	}
}

func TestLimit(t *testing.T) {
	used := func(tokens int, now time.Time) event {
		return event{Event: "usage", Usage: Usage{now.UTC().Format(hourFormat): tokens}}
	}
	alive, stopped := event{Event: "alive"}, event{Event: "stopped", Text: "Saved"}
	const minute = time.Minute
	type step struct {
		after  time.Duration
		tokens int // 0 means that e happens
		e      event
		want   string // what the watcher does
	}
	for _, tt := range []struct {
		name  string
		save  error
		steps []step
	}{
		{"warn once", nil, []step{{0, 700, alive, ""}, {0, 800, alive, "80%"}, {0, 900, alive, ""}, {0, 0, stopped, "finished"}}},
		{"save, then stop", nil, []step{{0, 1000, alive, "reached save"}, {minute, 1010, alive, ""}, {minute, 0, stopped, "stop stopped"}}},
		{"Claude does not answer", nil, []step{{0, 1000, alive, "reached save"}, {4 * minute, 0, alive, ""}, {2 * minute, 0, alive, "stop stopped"}}},
		{"nothing to save", errors.New("no session"), []step{{0, 1000, alive, "reached save"}, {0, 0, alive, "stop stopped"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setup(t)
			b := create(t, "limit")
			if err := b.SetLimit(1000); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			var did []string
			do := func(what string) { did = append(did, what) }
			w := &watcher{id: b.ID, now: func() time.Time { return now },
				save: func(*Box) error { do("save"); return tt.save },
				stop: func(*Box, bool) error { do("stop"); return nil },
				notify: func(title, _ string) error {
					for _, word := range []string{"80%", "reached", "stopped at", "finished"} {
						if strings.Contains(title, word) {
							do(strings.TrimSuffix(word, " at"))
						}
					}
					return nil
				}}
			start := now
			for i, s := range tt.steps {
				now = now.Add(s.after)
				e := s.e
				if s.tokens > 0 {
					e = used(s.tokens, start)
				}
				did = nil
				if err := w.on(e); err != nil {
					t.Fatal(err)
				}
				if got := strings.Join(did, " "); got != s.want {
					t.Errorf("step %d: did %q, want %q", i, got, s.want)
				}
			}
		})
	}
}
