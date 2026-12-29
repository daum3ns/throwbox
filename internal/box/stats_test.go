package box

import "testing"

func TestParseStats(t *testing.T) {
	got := parseStats("Domain: 'throwbox-a'\n  cpu.time=100\n  balloon.usable=50\n  oops\n\nDomain: 'throwbox-b'\n  cpu.time=7\n")
	if len(got) != 2 || got["throwbox-a"]["cpu.time"] != 100 || got["throwbox-a"]["balloon.usable"] != 50 || got["throwbox-b"]["cpu.time"] != 7 {
		t.Errorf("got %v", got)
	}
}
