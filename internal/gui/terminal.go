package gui

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"syscall"
	"unsafe"
)

// A terminal on the page is one long answer from the server: first a line
// with its ID, then everything that "throwbox attach" prints. What the user
// types comes in separate requests. When the page is closed, the answer ends,
// and attach with it. Claude keeps working, because it runs in tmux.

type size struct{ Cols, Rows uint16 }

var boxID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func (s *server) openTerminal(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Box   string
		Setup bool // instead of a box
		size
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1000)).Decode(&request); err != nil || !request.Setup && !boxID.MatchString(request.Box) {
		http.Error(w, "which box?", http.StatusBadRequest)
		return
	}
	cmd := exec.Command(s.program, "attach", request.Box)
	if request.Setup {
		cmd = exec.Command(s.program, "setup")
	}
	defer s.visit()()
	screen, err := startInTerminal(cmd, request.size)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	id := rand.Text()
	s.terminals.Store(id, screen)
	defer func() {
		s.terminals.Delete(id)
		screen.Close() // like closing the window: attach gets a hangup signal
		cmd.Wait()
	}()
	go func() {
		<-r.Context().Done()
		screen.Close()
	}()

	w.Header().Set("Content-Type", "application/octet-stream")
	fmt.Fprintln(w, id)
	out := http.NewResponseController(w)
	out.Flush()
	buffer := make([]byte, 32<<10)
	for {
		n, err := screen.Read(buffer)
		if n > 0 {
			if _, err := w.Write(buffer[:n]); err != nil {
				return
			}
			out.Flush()
		}
		if err != nil {
			return // attach has ended, or the page is gone
		}
	}
}

// terminal finds the one that a request is about.
func (s *server) terminal(w http.ResponseWriter, r *http.Request) *os.File {
	if screen, ok := s.terminals.Load(r.PathValue("id")); ok {
		return screen.(*os.File)
	}
	http.Error(w, "this terminal is closed", http.StatusNotFound)
	return nil
}

func (s *server) typeInto(w http.ResponseWriter, r *http.Request) {
	if screen := s.terminal(w, r); screen != nil {
		if _, err := io.Copy(screen, http.MaxBytesReader(w, r.Body, 10<<20)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		reply(w, true)
	}
}

func (s *server) resize(w http.ResponseWriter, r *http.Request) {
	if screen := s.terminal(w, r); screen != nil {
		var to size
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1000)).Decode(&to)
		if err == nil {
			err = setSize(screen, to)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reply(w, true)
	}
}

// startInTerminal starts a program in a new pseudo terminal and returns our
// end of it.
func startInTerminal(cmd *exec.Cmd, to size) (screen *os.File, err error) {
	screen, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			screen.Close()
		}
	}()
	var number, unlock int32
	if err := errors.Join(
		ioctl(screen, syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)),
		ioctl(screen, syscall.TIOCGPTN, unsafe.Pointer(&number)),
		setSize(screen, to)); err != nil {
		return nil, err
	}
	inside, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	defer inside.Close()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inside, inside, inside
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	return screen, cmd.Start()
}

func setSize(screen *os.File, to size) error {
	if to.Cols < 2 || to.Rows < 2 || to.Cols > 1000 || to.Rows > 1000 {
		return errors.New("this terminal size is not possible")
	}
	value := struct{ rows, cols, x, y uint16 }{rows: to.Rows, cols: to.Cols}
	return ioctl(screen, syscall.TIOCSWINSZ, unsafe.Pointer(&value))
}

func ioctl(file *os.File, request uintptr, value unsafe.Pointer) error {
	conn, err := file.SyscallConn() // unlike Fd, this keeps Close working during a Read
	if err != nil {
		return err
	}
	var errno syscall.Errno
	if err := conn.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, request, uintptr(value))
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}
