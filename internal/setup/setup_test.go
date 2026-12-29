package setup

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

// pc is a PC that starts without anything.
type pc struct {
	problems, builds int
	image, login     bool
	buildFails       bool
	lines            []string // what the user types
}

func (p *pc) system() System {
	return System{
		Problems: func() []Problem {
			if p.problems == 0 {
				return nil
			}
			p.problems-- // the user fixes one each time
			return []Problem{{"Missing: virsh", "install it"}}
		},
		HasImage: func() bool { return p.image },
		BuildImage: func() error {
			p.builds++
			if p.buildFails {
				return errors.New("no internet")
			}
			p.image = true
			return nil
		},
		LoggedIn: func() bool { return p.login },
		SaveToken: func(token string) error {
			if p.login = token == "good"; !p.login {
				return errors.New("not a token")
			}
			return nil
		},
		ReadLine: func(bool) (string, error) {
			if len(p.lines) == 0 {
				return "", io.EOF
			}
			line := p.lines[0]
			p.lines = p.lines[1:]
			return line, nil
		},
		Firewall: func() bool { return false },
	}
}

func TestRun(t *testing.T) {
	for _, tt := range []struct {
		name  string
		pc    pc
		want  string // in the output or the error
		ready bool
	}{
		{"everything there", pc{image: true, login: true}, "Throwbox is ready", true},
		{"new PC", pc{problems: 2, lines: []string{"", "", "", "bad", "good"}}, "not a token", true},
		{"does not want the image", pc{lines: []string{"no"}}, "base image is missing", false},
		{"build fails", pc{buildFails: true, lines: []string{"y", "good"}}, "no internet", false},
		{"closed at the programs", pc{problems: 1}, "install it", false},
		{"closed at the login", pc{image: true}, "login is missing", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			s := tt.pc.system()
			if err := s.Run(&out); err != nil {
				out.WriteString(err.Error())
			}
			if !strings.Contains(out.String(), tt.want) || s.Ready() != tt.ready {
				t.Errorf("ready = %v, output:\n%s", s.Ready(), out.String())
			}
		})
	}
}

func TestInstallCommand(t *testing.T) {
	for release, want := range map[string]string{
		"NAME=x\nID=arch\n": "pacman", "ID=cachyos\nID_LIKE=arch\n": "pacman", "ID=debian": "apt", "ID=ubuntu\nID_LIKE=debian": "apt",
		"ID=linuxmint\nID_LIKE=\"ubuntu debian\"": "apt", "ID=fedora": "dnf", "ID=\"other\"": "package manager", "": "package manager",
	} {
		if got := installCommand(release); !strings.Contains(got, want) {
			t.Errorf("%q: %s", release, got)
		}
	}
}

func TestReadmeShowsTheSameCommands(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	for system, command := range Install {
		if !strings.Contains(string(readme), "`"+command+"`") {
			t.Errorf("the README has another command for %s", system)
		}
	}
}
