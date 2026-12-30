package box

import (
	"testing"
	"time"
)

func TestRuntime(t *testing.T) {
	setup(t)
	b := create(t, "clock")
	start := time.Now().Truncate(time.Second)
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	check := func(running bool, now, wantSince time.Time, wantMinutes int) {
		t.Helper()
		since, total := b.Runtime(running, now)
		if !since.Equal(wantSince) || total.Round(time.Second) != time.Duration(wantMinutes)*time.Minute {
			t.Errorf("Runtime = %v, %v, want %v, %d minutes", since, total, wantSince, wantMinutes)
		}
	}
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	check(false, at(0), time.Time{}, 0)
	do(b.stillRuns(at(0))) // nothing to note yet
	do(b.beginRun(at(0)))
	check(true, at(5), at(0), 5)
	do(b.stillRuns(at(10)))
	check(false, at(60), at(0), 10) // stopped, or the PC crashed
	do(b.beginRun(at(100)))
	check(true, at(103), at(100), 13)
	do(b.stillRuns(at(107)))
	check(false, at(500), at(100), 17)
	check(true, at(90), at(100), 10) // the clock was set back
}

func TestStartNotesTheTime(t *testing.T) {
	setup(t)
	b := create(t, "noted")
	before := time.Now()
	if _, err := b.Start(); err != nil {
		t.Fatal(err)
	}
	if since, _ := b.Runtime(true, time.Now()); since.Before(before) {
		t.Errorf("since = %v", since)
	}
	if err := b.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, total := b.Runtime(false, time.Now()); total <= 0 {
		t.Errorf("total = %v", total)
	}
}
