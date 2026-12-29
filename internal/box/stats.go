package box

import (
	"strconv"
	"strings"
	"time"
)

// Stats is what a running box uses right now.
type Stats struct {
	Name   string  `json:"name"`
	CPU    int     `json:"cpu"`     // percent of the threads of the box
	UsedGB float64 `json:"used_gb"` // RAM used inside the box
	RAM    int     `json:"ram_gb"`  // RAM reserved for the box
}

// AllStats measures all running boxes for a moment.
func AllStats() ([]Stats, error) {
	boxes, err := List()
	if err != nil {
		return nil, err
	}
	on, err := virsh("list", "--uuid")
	if err != nil {
		return nil, err
	}
	names := []string{}
	running := []*Box{}
	for _, b := range boxes {
		if strings.Contains(on, b.UUID) {
			running, names = append(running, b), append(names, b.UUID)
		}
	}
	stats := []Stats{}
	if len(running) == 0 {
		return stats, nil
	}
	measure := func() (map[string]map[string]float64, time.Time, error) {
		out, err := virsh(append([]string{"domstats", "--cpu-total", "--balloon"}, names...)...)
		return parseStats(out), time.Now(), err
	}
	before, start, err := measure()
	if err != nil {
		return nil, err
	}
	time.Sleep(400 * time.Millisecond)
	after, end, err := measure()
	if err != nil {
		return nil, err
	}
	for _, b := range running {
		x, y := before[b.VMName()], after[b.VMName()]
		cpu := (y["cpu.time"] - x["cpu.time"]) / float64(end.Sub(start).Nanoseconds()) / float64(b.CPUs) * 100
		used := (y["balloon.available"] - y["balloon.usable"]) / (1 << 20) // from KiB
		stats = append(stats, Stats{b.Name, int(min(max(cpu, 0), 100)), float64(int(used*10+0.5)) / 10, b.RAM})
	}
	return stats, nil
}

// parseStats reads lines like "cpu.time=123" below "Domain: 'name'".
func parseStats(out string) map[string]map[string]float64 {
	all := map[string]map[string]float64{}
	var current map[string]float64
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(line, "Domain: "); ok {
			current = map[string]float64{}
			all[strings.Trim(name, "'")] = current
		} else if key, value, ok := strings.Cut(line, "="); ok && current != nil {
			if n, err := strconv.ParseFloat(value, 64); err == nil {
				current[key] = n
			}
		}
	}
	return all
}
