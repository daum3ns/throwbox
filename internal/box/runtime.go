package box

import (
	"encoding/json"
	"errors"
	"os"
	"time"
)

// Runtime says how long a box has been running. It is stored in runtime.json.
//
// While the box runs, the watcher touches that file every few seconds. So the
// time of its last change is when the box was last seen running, and nothing is
// lost if the PC crashes.
type Runtime struct {
	Since   time.Time `json:"since"`   // the last start
	Earlier float64   `json:"earlier"` // seconds, all runs before that one
}

// Runtime returns the last start and the total time, or zeros if the box did not
// start yet.
func (b *Box) Runtime(running bool, now time.Time) (since time.Time, total time.Duration) {
	var r Runtime
	data, err := os.ReadFile(b.path("runtime.json"))
	if err != nil || json.Unmarshal(data, &r) != nil {
		return time.Time{}, 0
	}
	end := now
	if !running {
		info, err := os.Stat(b.path("runtime.json"))
		if err != nil {
			return time.Time{}, 0
		}
		end = info.ModTime()
	}
	total = time.Duration(r.Earlier * float64(time.Second))
	if end.After(r.Since) {
		total += end.Sub(r.Since)
	}
	return r.Since, total
}

// beginRun notes a start.
func (b *Box) beginRun(now time.Time) error {
	_, total := b.Runtime(false, now)
	return writeJSON(b.path("runtime.json"), Runtime{now, total.Seconds()})
}

// stillRuns notes that the box is running at this moment.
func (b *Box) stillRuns(now time.Time) error {
	err := os.Chtimes(b.path("runtime.json"), now, now)
	if errors.Is(err, os.ErrNotExist) {
		return nil // started by an older version
	}
	return err
}
