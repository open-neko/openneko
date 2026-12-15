//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	firstUID    = 20000
	lastUID     = 29999
	browser     = "firefox-esr"
	actTimeout  = 60 * time.Second
	settleFor   = 700 * time.Millisecond
	fileMaxSize = 4 << 20
)

// Server keeps one desktop for each person. A person is an opaque id that
// OpenNeko sends; the service gives it one Linux user.
type Server struct {
	Key      string
	Homes    string
	Idle     time.Duration
	MaxAwake int

	mu       sync.Mutex
	users    map[string]int
	desktops map[string]*desktop
}

type desktop struct {
	uid int
	// mu holds one act at a time on the desktop.
	mu       sync.Mutex
	awake    bool
	lastUse  time.Time
	snapshot string
}

var idPattern = regexp.MustCompile(`^[a-f0-9]{16,64}$`)

type refusal string

func (r refusal) Error() string { return string(r) }

func (s *Server) usersFile() string { return filepath.Join(s.Homes, "users.json") }

func (s *Server) loadUsers() error {
	s.users = map[string]int{}
	if err := os.MkdirAll(s.Homes, 0o711); err != nil {
		return err
	}
	raw, err := os.ReadFile(s.usersFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, &s.users)
}

// desktopOf gives the desktop of a person, and a Linux user on first use.
func (s *Server) desktopOf(id string) (*desktop, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.desktops[id]; d != nil {
		return d, nil
	}
	uid, known := s.users[id]
	if !known {
		uid = firstUID
		for _, used := range s.users {
			if used >= uid {
				uid = used + 1
			}
		}
		if uid > lastUID {
			return nil, errors.New("no free user for a new computer")
		}
		s.users[id] = uid
		raw, _ := json.Marshal(s.users)
		tmp := s.usersFile() + ".tmp"
		if err := os.WriteFile(tmp, raw, 0o600); err != nil {
			return nil, err
		}
		if err := os.Rename(tmp, s.usersFile()); err != nil {
			return nil, err
		}
	}
	d := &desktop{uid: uid}
	s.desktops[id] = d
	return d, nil
}

func (d *desktop) home(homes string) string { return filepath.Join(homes, strconv.Itoa(d.uid)) }

func (d *desktop) env(homes string) []string {
	uid := strconv.Itoa(d.uid)
	return []string{
		"HOME=" + d.home(homes), "USER=u" + uid, "XDG_RUNTIME_DIR=/run/user/" + uid, "DISPLAY=:" + strconv.Itoa(d.uid-19900),
		"XAUTHORITY=/run/desktop/" + uid + "/xauth", "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/" + uid + "/bus",
		"PATH=/usr/local/bin:/usr/bin:/bin", "GNOME_ACCESSIBILITY=1", "LANG=C.UTF-8",
	}
}

// run runs a command as the person of the desktop, with none of the
// service's variables.
func (s *Server) run(ctx context.Context, d *desktop, stdin io.Reader, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = d.env(s.Homes)
	cmd.Dir = d.home(s.Homes)
	cmd.Stdin = stdin
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(d.uid), Gid: uint32(d.uid), Groups: []uint32{uint32(d.uid)}}, Setpgid: true}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &limited{w: &out, left: 16 << 20}, &limited{w: &errOut, left: 64 << 10}
	err := cmd.Run()
	if err != nil {
		return out.Bytes(), fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(errOut.String()))
	}
	return out.Bytes(), nil
}

type limited struct {
	w    io.Writer
	left int
}

func (l *limited) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > l.left {
		p = p[:l.left]
	}
	l.left -= len(p)
	_, err := l.w.Write(p)
	return n, err
}

// wake starts the desktop when it sleeps. The caller holds d.mu.
func (s *Server) wake(ctx context.Context, d *desktop) error {
	d.lastUse = time.Now()
	if d.awake {
		pid, err := os.ReadFile("/run/desktop/" + strconv.Itoa(d.uid) + "/session.pid")
		if n, _ := strconv.Atoi(strings.TrimSpace(string(pid))); err == nil && n > 0 && syscall.Kill(n, 0) == nil {
			return nil
		}
		d.awake = false
	}
	s.makeRoom(d)
	cmd := exec.CommandContext(ctx, "/usr/local/bin/desktop-start", strconv.Itoa(d.uid))
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "OPENNEKO_COMPUTER_HOMES=" + s.Homes}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("the desktop did not start: %w: %s", err, strings.TrimSpace(string(out)))
	}
	d.awake, d.snapshot = true, ""
	// The browser needs a moment before its window answers.
	for i := 0; i < 80; i++ {
		var windows []json.RawMessage
		if data, err := s.agent(ctx, d, nil, "list-windows", "--app", browser); err == nil && json.Unmarshal(data, &windows) == nil && len(windows) > 0 {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("the browser of the desktop did not open a window")
}

// makeRoom lets the desktop that waited longest sleep when the most
// desktops that can be awake at once are awake.
func (s *Server) makeRoom(next *desktop) {
	s.mu.Lock()
	var awake []*desktop
	for _, d := range s.desktops {
		if d != next && d.awake {
			awake = append(awake, d)
		}
	}
	s.mu.Unlock()
	if len(awake) < s.MaxAwake {
		return
	}
	sort.Slice(awake, func(i, j int) bool { return awake[i].lastUse.Before(awake[j].lastUse) })
	oldest := awake[0]
	oldest.mu.Lock()
	s.sleep(oldest)
	oldest.mu.Unlock()
}

// sleep stops the desktop. Its home stays. The caller holds d.mu.
func (s *Server) sleep(d *desktop) {
	cmd := exec.Command("/usr/local/bin/desktop-stop", strconv.Itoa(d.uid))
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
	_ = cmd.Run()
	d.awake, d.snapshot = false, ""
}

func (s *Server) sleepIdle(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		s.mu.Lock()
		list := make([]*desktop, 0, len(s.desktops))
		for _, d := range s.desktops {
			list = append(list, d)
		}
		s.mu.Unlock()
		for _, d := range list {
			d.mu.Lock()
			if d.awake && time.Since(d.lastUse) > s.Idle {
				s.sleep(d)
			}
			d.mu.Unlock()
		}
	}
}

func (s *Server) stopAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.desktops {
		d.mu.Lock()
		if d.awake {
			s.sleep(d)
		}
		d.mu.Unlock()
	}
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	mux.HandleFunc("/v1/computers/{id}", s.guard(s.state))
	mux.HandleFunc("POST /v1/computers/{id}/wake", s.guard(s.wakeRoute))
	mux.HandleFunc("POST /v1/computers/{id}/sleep", s.guard(s.sleepRoute))
	mux.HandleFunc("POST /v1/computers/{id}/act", s.guard(s.act))
	mux.HandleFunc("POST /v1/computers/{id}/input", s.guard(s.input))
	mux.HandleFunc("GET /v1/computers/{id}/screen", s.guard(s.screen))
	mux.HandleFunc("GET /v1/computers/{id}/files", s.guard(s.files))
	mux.HandleFunc("/v1/computers/{id}/files/{path...}", s.guard(s.file))
	return mux
}

func sendJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	var r refusal
	if errors.As(err, &r) {
		sendJSON(w, http.StatusConflict, map[string]string{"error": string(r)})
		return
	}
	fmt.Fprintf(os.Stderr, "openneko computer: %v\n", err)
	sendJSON(w, http.StatusInternalServerError, map[string]string{"error": "the computer failed; try again"})
}

func (s *Server) guard(next func(w http.ResponseWriter, r *http.Request, d *desktop)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(key), []byte(s.Key)) != 1 {
			sendJSON(w, http.StatusUnauthorized, map[string]string{"error": "bad key"})
			return
		}
		id := r.PathValue("id")
		if !idPattern.MatchString(id) {
			sendJSON(w, http.StatusBadRequest, map[string]string{"error": "bad computer id"})
			return
		}
		d, err := s.desktopOf(id)
		if err != nil {
			fail(w, err)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, fileMaxSize)
		d.mu.Lock()
		defer d.mu.Unlock()
		next(w, r, d)
	}
}

func (s *Server) state(w http.ResponseWriter, r *http.Request, d *desktop) {
	if r.Method != http.MethodGet {
		sendJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	out := map[string]string{"state": "asleep", "url": "", "title": ""}
	if _, err := os.Stat(d.home(s.Homes)); errors.Is(err, os.ErrNotExist) {
		out["state"] = "none"
	}
	if d.awake {
		out["state"] = "awake"
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		if page, err := s.pageText(ctx, d); err == nil {
			out["url"], out["title"] = page.URL, page.Title
		}
	}
	sendJSON(w, http.StatusOK, out)
}

func (s *Server) wakeRoute(w http.ResponseWriter, r *http.Request, d *desktop) {
	if err := s.wake(r.Context(), d); err != nil {
		fail(w, err)
		return
	}
	sendJSON(w, http.StatusOK, map[string]string{"state": "awake"})
}

func (s *Server) sleepRoute(w http.ResponseWriter, _ *http.Request, d *desktop) {
	s.sleep(d)
	sendJSON(w, http.StatusOK, map[string]string{"state": "asleep"})
}

func (s *Server) screen(w http.ResponseWriter, r *http.Request, d *desktop) {
	if !d.awake {
		fail(w, refusal("the computer sleeps"))
		return
	}
	d.lastUse = time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	shot := "/run/desktop/" + strconv.Itoa(d.uid) + "/screen.jpg"
	if _, err := s.run(ctx, d, nil, "scrot", "-o", "-q", "60", shot); err != nil {
		fail(w, err)
		return
	}
	raw, err := os.ReadFile(shot)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(raw)
}

// input is one click, scroll, text or key of a person who took over.
func (s *Server) input(w http.ResponseWriter, r *http.Request, d *desktop) {
	if !d.awake {
		fail(w, refusal("the computer sleeps"))
		return
	}
	d.lastUse = time.Now()
	var in struct {
		Kind      string
		X, Y, Dy  float64
		Text, Key string
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "bad input"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	at := []string{"mousemove", strconv.Itoa(int(in.X * 1280)), strconv.Itoa(int(in.Y * 800))}
	var args []string
	switch in.Kind {
	case "click":
		args = append(at, "click", "1")
	case "scroll":
		args = append(at, "click", "--repeat", "3", map[bool]string{true: "5", false: "4"}[in.Dy > 0])
	case "text":
		args = []string{"type", "--delay", "10", "--", in.Text}
	case "key":
		if !keyPattern.MatchString(in.Key) {
			sendJSON(w, http.StatusBadRequest, map[string]string{"error": "bad key"})
			return
		}
		args = []string{"key", "--", in.Key}
	default:
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "bad input kind"})
		return
	}
	if in.X < 0 || in.X > 1 || in.Y < 0 || in.Y > 1 || len(in.Text) > 2000 {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "bad input"})
		return
	}
	if _, err := s.run(ctx, d, nil, "xdotool", args...); err != nil {
		fail(w, err)
		return
	}
	d.snapshot = ""
	sendJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9_+]{1,32}$`)

// workspacePath gives the path of a file in the workspace folder of the
// person. The file work itself runs as the person, so a link in the folder
// gives the service no file that the person cannot read.
func workspacePath(raw string) (string, bool) {
	clean := filepath.Clean("/" + raw)
	if clean == "/" || strings.Contains(raw, "\x00") || len(raw) > 300 {
		return "", false
	}
	return "workspace" + clean, true
}

func (s *Server) files(w http.ResponseWriter, r *http.Request, d *desktop) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	list := []map[string]any{}
	if _, err := os.Stat(d.home(s.Homes)); err == nil {
		out, err := s.run(ctx, d, nil, "find", "workspace", "-type", "f", "-not", "-name", ".*", "-printf", `%P\t%s\t%T@\n`)
		if err != nil && len(out) == 0 {
			out = nil
		}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			cols := strings.Split(line, "\t")
			if len(cols) != 3 || len(list) >= 500 {
				continue
			}
			size, _ := strconv.ParseInt(cols[1], 10, 64)
			sec, _ := strconv.ParseFloat(cols[2], 64)
			list = append(list, map[string]any{"path": cols[0], "bytes": size, "changed": time.Unix(int64(sec), 0).UTC().Format(time.RFC3339)})
		}
	}
	sendJSON(w, http.StatusOK, map[string]any{"files": list})
}

func (s *Server) file(w http.ResponseWriter, r *http.Request, d *desktop) {
	path, ok := workspacePath(r.PathValue("path"))
	if !ok {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "bad path"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if _, err := os.Stat(d.home(s.Homes)); err != nil {
		if r.Method == http.MethodGet {
			http.NotFound(w, r)
			return
		}
		// A file write needs the home of the person: the first start makes it.
		if err := s.wake(ctx, d); err != nil {
			fail(w, err)
			return
		}
	}
	switch r.Method {
	case http.MethodGet:
		out, err := s.run(ctx, d, nil, "sh", "-c", `[ -f "$1" ] && head -c 4194304 -- "$1"`, "sh", path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(out)
	case http.MethodPut, http.MethodPost:
		script := `mkdir -p -- "$(dirname -- "$1")" && cat > "$1"`
		if r.Method == http.MethodPost {
			script = `mkdir -p -- "$(dirname -- "$1")" && cat >> "$1"`
		}
		if _, err := s.run(ctx, d, r.Body, "sh", "-c", script, "sh", path); err != nil {
			fail(w, err)
			return
		}
		sendJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case http.MethodDelete:
		_, _ = s.run(ctx, d, nil, "rm", "-f", "--", path)
		sendJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		sendJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}
