package box

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Usage counts tokens per hour, like {"2026-12-28T22": 1200}. The hours are in
// UTC, because the box does not know the user's time zone. It is stored in
// usage.json, so it can be read while the box is off.
//
// Cached tokens count as a tenth, similar to their price. How Claude's own
// limits count exactly is not public, so all of this is an estimate.
type Usage map[string]int

const hourFormat = "2006-01-02T15"

// Since adds up everything from this time on.
func (u Usage) Since(start time.Time) int {
	sum := 0
	for hour, tokens := range u {
		if t, err := time.Parse(hourFormat, hour); err == nil && !t.Before(start.UTC().Truncate(time.Hour)) {
			sum += tokens
		}
	}
	return sum
}

// Total adds up everything.
func (u Usage) Total() int { return u.Since(time.Time{}) }

// Midnight is when the current day began for the user, days ago.
func Midnight(now time.Time, days int) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d-days, 0, 0, 0, 0, now.Location())
}

// Usage returns what this box has used so far.
func (b *Box) Usage() Usage {
	usage := Usage{}
	if data, err := os.ReadFile(b.path("usage.json")); err == nil {
		json.Unmarshal(data, &usage)
	}
	return usage
}

// addUsage stores what the box reports. Claude Code deletes old logs after a
// while, so a number never gets smaller.
func (b *Box) addUsage(reported Usage) error {
	usage := b.Usage()
	for hour, tokens := range reported {
		if _, err := time.Parse(hourFormat, hour); err == nil && tokens > usage[hour] {
			usage[hour] = tokens
		}
	}
	return writeJSON(b.path("usage.json"), usage)
}

// SetLimit sets how many tokens the box may use per day. 0 means no limit.
func (b *Box) SetLimit(tokens int) error {
	unlock, err := b.lock()
	if err != nil {
		return err
	}
	defer unlock()
	b.Limit = tokens
	return b.save()
}

// The limit for all boxes together is stored beside them.
type settings struct {
	Limit int `json:"limit"`
}

func settingsFile() string { return filepath.Join(Home(), "settings.json") }

// LimitForAll returns the limit for all boxes together. 0 means no limit.
func LimitForAll() int {
	var s settings
	if data, err := os.ReadFile(settingsFile()); err == nil {
		json.Unmarshal(data, &s)
	}
	return s.Limit
}

// SetLimitForAll changes it.
func SetLimitForAll(tokens int) error {
	if err := os.MkdirAll(Home(), 0o700); err != nil {
		return err
	}
	return writeJSON(settingsFile(), settings{tokens})
}

// Budget compares a limit with what was used today.
type Budget struct {
	Used, Limit int
	What        string // what the limit is for
}

func (b Budget) Reached() bool { return b.Limit > 0 && b.Used >= b.Limit }
func (b Budget) Near() bool    { return b.Limit > 0 && b.Used >= b.Limit/5*4 }
func (b Budget) String() string {
	return fmt.Sprintf("%s of %s tokens used today by %s", FormatTokens(b.Used), FormatTokens(b.Limit), b.What)
}

// Budget returns the limit that is used up the most: the one of this box, or
// the one for all boxes.
func (b *Box) Budget(now time.Time) (Budget, error) {
	today := Midnight(now, 0)
	own := Budget{b.Usage().Since(today), b.Limit, b.Name}
	all := Budget{0, LimitForAll(), "all boxes"}
	if all.Limit == 0 {
		return own, nil
	}
	boxes, err := List()
	if err != nil {
		return own, err
	}
	for _, other := range boxes {
		all.Used += other.Usage().Since(today)
	}
	if own.Limit == 0 || float64(all.Used)/float64(all.Limit) > float64(own.Used)/float64(own.Limit) {
		return all, nil
	}
	return own, nil
}

// ParseTokens reads "500k", "1.5M", "20000" or "off".
func ParseTokens(s string) (int, error) {
	text, factor := strings.ToLower(strings.TrimSpace(s)), 1.0
	if text == "off" {
		return 0, nil
	}
	if rest, ok := strings.CutSuffix(text, "k"); ok {
		text, factor = rest, 1e3
	} else if rest, ok := strings.CutSuffix(text, "m"); ok {
		text, factor = rest, 1e6
	}
	n, err := strconv.ParseFloat(text, 64)
	if tokens := n * factor; err == nil && tokens >= 1 && tokens <= 1e12 {
		return int(tokens), nil
	}
	return 0, errors.New(`a limit looks like 500k, 2M or off`)
}

// FormatTokens writes 1234567 as "1.23M".
func FormatTokens(n int) string {
	switch {
	case n >= 999_500:
		return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", float64(n)/1e6), "0"), ".") + "M"
	case n >= 1000:
		return fmt.Sprintf("%.0fk", float64(n)/1e3)
	}
	return strconv.Itoa(n)
}

// writeJSON writes a file in one step, so nobody reads half of it.
func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".new", append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}
