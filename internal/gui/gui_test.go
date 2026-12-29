package gui

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// start runs the server with a stand-in for the throwbox command, which
// prints its arguments. It returns the address and the code from the link.
func start(t *testing.T) (url, code string) {
	t.Helper()
	program := filepath.Join(t.TempDir(), "throwbox")
	script := `#!/bin/sh
case $1 in
stop) echo 'throwbox: no luck' >&2; exit 1 ;;
put) printf '%s|' "$@"; cat ;;
attach)
    echo "pid $$ size $(stty size)"
    while read -r line; do
        [ "$line" = end ] && exit
        echo "got $line size $(stty size)"
    done ;;
*) printf '%s|' "$@" ;;
esac
`
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	opened, ended := make(chan string, 1), make(chan error, 1)
	go func() { ended <- Serve(ctx, program, func(url string) { opened <- url }) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-ended:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("the server does not end")
		}
	})
	url, code, _ = strings.Cut(<-opened, "/#")
	return url, code
}

func post(t *testing.T, url, body string, headers ...string) (int, string) {
	t.Helper()
	r, err := http.NewRequest("POST", url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(headers); i += 2 {
		if headers[i] == "Host" {
			r.Host = headers[i+1]
		}
		r.Header.Set(headers[i], headers[i+1])
	}
	response, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(data)
}

func login(t *testing.T, url, code string) string {
	t.Helper()
	status, body := post(t, url+"/api/login", `{"code":"`+code+`"}`)
	var answer struct{ Key string }
	if json.Unmarshal([]byte(body), &answer); status != 200 || answer.Key == "" {
		t.Fatalf("login: %d %s", status, body)
	}
	return answer.Key
}

func TestRun(t *testing.T) {
	url, code := start(t)
	key := login(t, url, code)
	for body, want := range map[string]string{
		`{"args":["list","--json"]}`:         `{"error":"","ok":true,"out":"list|--json|"}`,
		`{"args":["new","a b","--win=$x;"]}`: `{"error":"","ok":true,"out":"new|a b|--win=$x;|"}`, // no shell in between
		`{"args":["stop","x"]}`:              `{"error":"throwbox: no luck\n","ok":false,"out":""}`,
	} {
		if status, got := post(t, url+"/api/run", body, "X-Throwbox-Key", key); status != 200 || strings.TrimSpace(got) != want {
			t.Errorf("%s = %d %s, want %s", body, status, got, want)
		}
	}
	for _, body := range []string{`{"args":[]}`, `{"args":["attach","x"]}`, `{"args":["shell","x","rm"]}`, `{"args":["login"]}`, `{"args":["put","x","/etc/passwd"]}`, `{"args":["gui"]}`, `oops`} {
		if status, _ := post(t, url+"/api/run", body, "X-Throwbox-Key", key); status < 400 {
			t.Errorf("the page may run %s", body)
		}
	}
}

func TestOnlyThePageGetsIn(t *testing.T) {
	url, code := start(t)
	if !strings.HasPrefix(url, "http://127.0.0.1:") {
		t.Errorf("reachable from outside: %s", url)
	}
	for _, wrong := range []string{"", "x", code + "x"} {
		if status, _ := post(t, url+"/api/login", `{"code":"`+wrong+`"}`); status != 403 {
			t.Errorf("login with %q = %d", wrong, status)
		}
	}
	key := login(t, url, code)
	if status, _ := post(t, url+"/api/login", `{"code":"`+code+`"}`); status != 403 {
		t.Error("the code works twice")
	}
	run := func(headers ...string) int {
		status, _ := post(t, url+"/api/run", `{"args":["list"]}`, headers...)
		return status
	}
	host := strings.TrimPrefix(url, "http://")
	for name, headers := range map[string][]string{
		"no key":                    nil,
		"wrong key":                 {"X-Throwbox-Key", "x"},
		"code instead of key":       {"X-Throwbox-Key", code},
		"another website":           {"X-Throwbox-Key", key, "Origin", "https://evil.example"},
		"another program's website": {"X-Throwbox-Key", key, "Origin", "http://127.0.0.1:1"},
		"sandboxed page":            {"X-Throwbox-Key", key, "Origin", "null"},
		"a name that leads here":    {"X-Throwbox-Key", key, "Host", "evil.example"},
	} {
		if status := run(headers...); status != 403 {
			t.Errorf("%s: %d", name, status)
		}
	}
	if status := run("X-Throwbox-Key", key, "Origin", "http://"+host); status != 200 {
		t.Errorf("the page itself: %d", status)
	}
}

func TestInbox(t *testing.T) {
	url, code := start(t)
	key := login(t, url, code)
	_, got := post(t, url+"/api/inbox/my-box/a%20%2F..%2Fb.md", "content", "X-Throwbox-Key", key)
	if want := `{"error":"","ok":true,"out":"put|--as=a /../b.md|my-box|-|content"}`; strings.TrimSpace(got) != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if status, _ := post(t, url+"/api/inbox/--as=x/b", "x", "X-Throwbox-Key", key); status != 400 {
		t.Errorf("accepted an option as the box: %d", status)
	}
	if status, _ := post(t, url+"/api/inbox/my-box/b", "x"); status != 403 {
		t.Errorf("without a key: %d", status)
	}
}

func TestTerminal(t *testing.T) {
	url, code := start(t)
	key := login(t, url, code)
	for body, want := range map[string]int{
		`{"box":"--help","cols":80,"rows":24}`: 400, `{"box":"","cols":80,"rows":24}`: 400,
		`{"box":"x","cols":0,"rows":24}`: 500, `{"box":"x","cols":80,"rows":60000}`: 500,
	} {
		if status, _ := post(t, url+"/api/terminal", body, "X-Throwbox-Key", key); status != want {
			t.Errorf("%s = %d, want %d", body, status, want)
		}
	}
	open := func() (lines *bufio.Scanner, base string, pid int, closePage func()) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		r, _ := http.NewRequestWithContext(ctx, "POST", url+"/api/terminal", strings.NewReader(`{"box":"x","cols":80,"rows":24}`))
		r.Header.Set("X-Throwbox-Key", key)
		response, err := http.DefaultClient.Do(r)
		if err != nil || response.StatusCode != 200 {
			t.Fatalf("open: %v %v", response, err)
		}
		t.Cleanup(func() { response.Body.Close() })
		lines = bufio.NewScanner(response.Body)
		lines.Scan()
		base = url + "/api/terminal/" + lines.Text()
		lines.Scan()
		if n, _ := fmt.Sscanf(lines.Text(), "pid %d size 24 80", &pid); n != 1 {
			t.Fatalf("first line %q", lines.Text())
		}
		return lines, base, pid, cancel
	}
	expect := func(lines *bufio.Scanner, want string) {
		t.Helper()
		for lines.Scan() {
			if lines.Text() == want {
				return
			}
		}
		t.Errorf("the terminal ended before %q", want)
	}

	lines, base, _, _ := open()
	post(t, base+"/size", `{"cols":100,"rows":30}`, "X-Throwbox-Key", key)
	post(t, base+"/input", "héllo\n", "X-Throwbox-Key", key)
	expect(lines, "got héllo size 30 100")
	if status, _ := post(t, base+"/input", "x\n"); status != 403 {
		t.Errorf("typed without a key: %d", status)
	}
	post(t, base+"/input", "end\n", "X-Throwbox-Key", key)
	for lines.Scan() { // until the program has ended
	}
	if status, _ := post(t, base+"/input", "x\n", "X-Throwbox-Key", key); status != 404 {
		t.Errorf("the closed terminal answers %d", status)
	}

	_, _, pid, closePage := open()
	closePage()
	for range 100 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("the program runs on after the page was closed")
}

func TestPage(t *testing.T) {
	url, _ := start(t)
	for path, want := range map[string]string{"/": "<title>Throwbox</title>", "/app.js": "use strict", "/style.css": "--card", "/xterm/addon-fit.js": "FitAddon"} {
		response, err := http.Get(url + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if !strings.Contains(string(body), want) {
			t.Errorf("%s has no %q", path, want)
		}
		if policy := response.Header.Get("Content-Security-Policy"); !strings.Contains(policy, "default-src 'self'") || strings.Contains(policy, "script-src") {
			t.Errorf("%s: policy %q", path, policy)
		}
		// Nothing may load from the internet.
		if path != "/app.js" && strings.Contains(strings.ReplaceAll(string(body), "http://www.w3.org/2000/svg", ""), "http") {
			t.Errorf("%s contains a link", path)
		}
	}
}

// The server ends by itself when the page is closed, but not while it is
// reloaded or while a command runs.
func TestServerEndsWithThePage(t *testing.T) {
	arrive, leave := arriveTime, leaveTime
	arriveTime, leaveTime = 400*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { arriveTime, leaveTime = arrive, leave })
	runs := func(url string) bool {
		response, err := http.Get(url)
		if err == nil {
			response.Body.Close()
		}
		return err == nil
	}

	url, code := start(t)
	key := login(t, url, code)
	openPage := func() (closePage func()) {
		ctx, cancel := context.WithCancel(context.Background())
		r, _ := http.NewRequestWithContext(ctx, "POST", url+"/api/here", nil)
		r.Header.Set("X-Throwbox-Key", key)
		go http.DefaultClient.Do(r)
		return cancel
	}
	closePage := openPage()
	time.Sleep(700 * time.Millisecond)
	if !runs(url) {
		t.Fatal("the server ended although the page is open")
	}
	closePage()
	time.Sleep(100 * time.Millisecond)
	closePage = openPage() // reloaded
	time.Sleep(500 * time.Millisecond)
	if !runs(url) {
		t.Fatal("the server ended while the page was reloaded")
	}
	closePage()
	time.Sleep(700 * time.Millisecond)
	if runs(url) {
		t.Error("the server still runs after the page was closed")
	}

	url, _ = start(t)
	time.Sleep(700 * time.Millisecond)
	if runs(url) {
		t.Error("the server waits forever for a page that never comes")
	}
}

func TestSetupInTerminal(t *testing.T) {
	url, code := start(t)
	key := login(t, url, code)
	_, got := post(t, url+"/api/terminal", `{"setup":true,"cols":80,"rows":24}`, "X-Throwbox-Key", key)
	if _, output, _ := strings.Cut(got, "\n"); !strings.HasPrefix(output, "setup|") {
		t.Errorf("the terminal shows %q", output)
	}
}
