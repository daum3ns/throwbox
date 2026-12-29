package gui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// start runs the server with a stand-in for the throwbox command, which
// prints its arguments. It returns the address and the code from the link.
func start(t *testing.T) (url, code string) {
	t.Helper()
	program := filepath.Join(t.TempDir(), "throwbox")
	script := "#!/bin/sh\n[ \"$1\" = stop ] && echo 'throwbox: no luck' >&2 && exit 1\nprintf '%s|' \"$@\"\n"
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
	for _, body := range []string{`{"args":[]}`, `{"args":["attach","x"]}`, `{"args":["shell","x","rm"]}`, `{"args":["login"]}`, `{"args":["gui"]}`, `oops`} {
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

func TestPage(t *testing.T) {
	url, _ := start(t)
	for path, want := range map[string]string{"/": "<title>Throwbox</title>", "/app.js": "use strict", "/style.css": "--card"} {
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
