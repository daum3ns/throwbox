// Package gui shows Throwbox in the browser.
//
// The server only hands out the page and runs the throwbox command for it. It
// is reachable from this PC only, and every request needs a secret key, so
// other websites and programs cannot control it.
package gui

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"
)

//go:embed web
var web embed.FS

// allowed are the commands the page may run. "attach" needs a
// terminal, see terminal.go, and "put" a file, see inbox.
var allowed = []string{"new", "list", "start", "stop", "delete", "open", "port", "usage", "limit", "stats", "setup"}

type server struct {
	program string // the throwbox command
	host    string // like 127.0.0.1:40000
	key     string // needed for every request

	mu   sync.Mutex
	code string // opens the page once, see login

	terminals sync.Map // ID: *os.File, see terminal.go

	visitors int         // open pages and running commands, see visit
	leave    *time.Timer // ends the server when nobody is left
}

// Serve starts the server and calls open with the address of the page. It
// runs until ctx ends or the page has been closed for a while.
func Serve(ctx context.Context, program string, open func(url string)) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := &server{program: program, host: listener.Addr().String(), key: rand.Text(), code: rand.Text()}
	s.leave = time.AfterFunc(arriveTime, cancel)
	web := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		web.Close()
	}()
	// The part after # never leaves the browser.
	open("http://" + s.host + "/#" + s.code)
	if err := web.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *server) handler() http.Handler {
	files, err := fs.Sub(web, "web")
	if err != nil {
		panic(err) // the files are part of the program
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(files))
	mux.HandleFunc("POST /api/login", s.login)
	mux.Handle("POST /api/run", s.withKey(s.run))
	mux.Handle("POST /api/here", s.withKey(s.here))
	mux.Handle("POST /api/inbox/{box}/{name}", s.withKey(s.inbox))
	mux.Handle("POST /api/terminal", s.withKey(s.openTerminal))
	mux.Handle("POST /api/terminal/{id}/input", s.withKey(s.typeInto))
	mux.Handle("POST /api/terminal/{id}/size", s.withKey(s.resize))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; "+
			"font-src 'self' data:; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		// A website can point its own name at 127.0.0.1, but not change these.
		origin := r.Header.Get("Origin")
		if r.Host != s.host || origin != "" && origin != "http://"+s.host {
			http.Error(w, "this address is not allowed", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// The browser needs time to start, and a page is away for a moment when it is
// reloaded.
var arriveTime, leaveTime = 2 * time.Minute, 30 * time.Second

// visit counts something that keeps the server running, until done is called.
func (s *server) visit() (done func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.visitors++
	s.leave.Stop()
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.visitors--; s.visitors == 0 {
			s.leave.Reset(leaveTime)
		}
	}
}

// here is a request that stays open as long as the page.
func (s *server) here(w http.ResponseWriter, r *http.Request) {
	defer s.visit()()
	io.Copy(io.Discard, r.Body)
	http.NewResponseController(w).Flush()
	<-r.Context().Done()
}

// login exchanges the code from the address for the key. The code works only
// once, because other programs may see it when the browser is started.
func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var request struct{ Code string }
	json.NewDecoder(http.MaxBytesReader(w, r.Body, 1000)).Decode(&request)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.code == "" || !same(request.Code, s.code) {
		http.Error(w, "please start throwbox again", http.StatusForbidden)
		return
	}
	s.code = ""
	reply(w, map[string]string{"key": s.key, "user": os.Getenv("USER")})
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func (s *server) withKey(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !same(r.Header.Get("X-Throwbox-Key"), s.key) {
			http.Error(w, "please start throwbox again", http.StatusForbidden)
			return
		}
		next(w, r)
	})
}

// run runs one throwbox command and returns what it printed.
func (s *server) run(w http.ResponseWriter, r *http.Request) {
	var request struct{ Args []string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&request); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if len(request.Args) == 0 || !slices.Contains(allowed, request.Args[0]) {
		http.Error(w, fmt.Sprintf("the page may not run %q", request.Args), http.StatusForbidden)
		return
	}
	// Not tied to the request: closing the page must not cut off a command.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	s.runCommand(w, exec.CommandContext(ctx, s.program, request.Args...))
}

// inbox passes a dropped file on to "throwbox put".
func (s *server) inbox(w http.ResponseWriter, r *http.Request) {
	if !boxID.MatchString(r.PathValue("box")) {
		http.Error(w, "which box?", http.StatusBadRequest)
		return
	}
	// Tied to the request: half a file is removed when the page is closed.
	cmd := exec.CommandContext(r.Context(), s.program, "put", "--as="+r.PathValue("name"), r.PathValue("box"), "-")
	cmd.Stdin = r.Body
	s.runCommand(w, cmd)
}

// runCommand returns what a command printed.
func (s *server) runCommand(w http.ResponseWriter, cmd *exec.Cmd) {
	defer s.visit()()
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reply(w, map[string]any{"ok": err == nil, "out": out.String(), "error": problem.String()})
}

func reply(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}
