package main

import (
	"bufio"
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
	"time"
)

const (
	browser     = "firefox-esr"
	actTimeout  = 90 * time.Second
	settleFor   = 700 * time.Millisecond
	fileMaxSize = 4 << 20
	desktopHome = "/home/desktop"
	desktopUser = "1000:1000"
)

// Server is the manager of the desktops. Each person gets one container
// with one volume for its home. A person is an opaque id that OpenNeko
// sends. The manager talks to Docker; it opens no page itself.
type Server struct {
	Key      string
	Name     string
	Image    string
	Memory   string
	CPUs     string
	Idle     time.Duration
	MaxAwake int

	mu       sync.Mutex
	desktops map[string]*desktop
}

type desktop struct {
	// name is the name of the container and of the home volume.
	name string
	// mu holds one act at a time on the desktop.
	mu       sync.Mutex
	awake    bool
	lastUse  time.Time
	snapshot string
}

var idPattern = regexp.MustCompile(`^[a-f0-9]{16,64}$`)

type refusal string

func (r refusal) Error() string { return string(r) }

func (s *Server) label() string { return "openneko.computer=" + s.Name }

func (s *Server) desktopOf(id string) *desktop {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.desktops[id]
	if d == nil {
		d = &desktop{name: s.Name + "-" + id}
		s.desktops[id] = d
	}
	return d
}

func (s *Server) docker(ctx context.Context, stdin io.Reader, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = stdin
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &limited{w: &out, left: 16 << 20}, &limited{w: &errOut, left: 64 << 10}
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(errOut.String()))
	}
	return out.Bytes(), nil
}

// locked are the limits that each container of a person gets: no
// capability, no new privilege, no root, a file system that stays as built.
func (s *Server) locked() []string {
	return []string{
		"--label", s.label(), "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--user", desktopUser,
		"--read-only", "--tmpfs", "/tmp:rw,nosuid,nodev,mode=1777,size=256m",
	}
}

// desktopArgs starts the desktop container of a person.
func (s *Server) desktopArgs(d *desktop) []string {
	args := append([]string{"run", "-d", "--rm", "--name", d.name, "--hostname", "computer", "--network", s.Name}, s.locked()...)
	return append(args,
		"--tmpfs", "/run/user/1000:rw,nosuid,nodev,uid=1000,gid=1000,mode=0700,size=64m",
		"--shm-size", "512m", "--memory", s.Memory, "--cpus", s.CPUs, "--pids-limit", "768",
		"-v", d.name+":"+desktopHome, s.Image)
}

// limitArgs sets the network limit of a desktop from a container that
// shares only its network. The desktop itself never holds NET_ADMIN.
func (s *Server) limitArgs(d *desktop) []string {
	return []string{
		"run", "--rm", "--label", s.label(), "--network", "container:" + d.name, "--cap-drop", "ALL", "--cap-add", "NET_ADMIN",
		"--security-opt", "no-new-privileges", "--user", "0:0", "--read-only", "--entrypoint", "/usr/local/bin/net-limit", s.Image,
	}
}

// fileArgs runs one command on the home of a desktop that sleeps, with no
// network.
func (s *Server) fileArgs(d *desktop, stdin bool, name string, args ...string) []string {
	out := []string{"run", "--rm"}
	if stdin {
		out = append(out, "-i")
	}
	out = append(append(out, "--network", "none"), s.locked()...)
	out = append(out, "--memory", "256m", "--pids-limit", "64", "-v", d.name+":"+desktopHome, "--entrypoint", name, s.Image)
	return append(out, args...)
}

// run runs a command as the person of the desktop: in the desktop when it
// is awake, and on its home alone when it sleeps.
func (s *Server) run(ctx context.Context, d *desktop, stdin io.Reader, name string, args ...string) ([]byte, error) {
	if !d.awake {
		return s.docker(ctx, stdin, s.fileArgs(d, stdin != nil, name, args...)...)
	}
	cmd := []string{"exec"}
	if stdin != nil {
		cmd = append(cmd, "-i")
	}
	return s.docker(ctx, stdin, append(append(cmd, d.name, name), args...)...)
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

func (s *Server) hasHome(ctx context.Context, d *desktop) bool {
	_, err := s.docker(ctx, nil, "volume", "inspect", d.name)
	return err == nil
}

func (s *Server) running(ctx context.Context, d *desktop) bool {
	out, err := s.docker(ctx, nil, "inspect", "-f", "{{.State.Running}}", d.name)
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

// wake starts the desktop when it sleeps. The caller holds d.mu.
func (s *Server) wake(ctx context.Context, d *desktop) error {
	d.lastUse = time.Now()
	if d.awake {
		if s.running(ctx, d) {
			return nil
		}
		d.awake = false
	}
	s.makeRoom(d)
	_, _ = s.docker(ctx, nil, "rm", "-f", d.name)
	if _, err := s.docker(ctx, nil, s.desktopArgs(d)...); err != nil {
		return fmt.Errorf("the desktop did not start: %w", err)
	}
	d.snapshot = ""
	err := s.open(ctx, d)
	if err != nil {
		d.awake = false
		_, _ = s.docker(context.Background(), nil, "rm", "-f", d.name)
	}
	return err
}

// open sets the network limit, then lets the session of the desktop start.
// The session waits for the file, so the browser makes no request before
// the limit holds.
func (s *Server) open(ctx context.Context, d *desktop) error {
	if _, err := s.docker(ctx, nil, s.limitArgs(d)...); err != nil {
		return fmt.Errorf("cannot limit the network of the desktop: %w", err)
	}
	if _, err := s.docker(ctx, nil, "exec", d.name, "touch", "/run/user/1000/go"); err != nil {
		return err
	}
	d.awake = true
	for i := 0; i < 120; i++ {
		var windows []json.RawMessage
		if data, err := s.agent(ctx, d, nil, "list-windows", "--app", browser); err == nil && json.Unmarshal(data, &windows) == nil && len(windows) > 0 {
			time.Sleep(settleFor)
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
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

// sleep stops the container of the desktop. Its home volume stays. The
// caller holds d.mu.
func (s *Server) sleep(d *desktop) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	_, _ = s.docker(ctx, nil, "stop", "-t", "15", d.name)
	_, _ = s.docker(ctx, nil, "rm", "-f", d.name)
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

// prepare checks Docker and the desktop image, makes the network of the
// desktops, and removes each container that an earlier run left.
func (s *Server) prepare(ctx context.Context) error {
	if _, err := s.docker(ctx, nil, "version", "--format", "{{.Server.Version}}"); err != nil {
		return fmt.Errorf("cannot reach Docker; give the service the Docker socket: %w", err)
	}
	if _, err := s.docker(ctx, nil, "image", "inspect", "-f", "{{.Id}}", s.Image); err != nil {
		return fmt.Errorf("the desktop image %q is missing; build it with: docker build --target desktop -t %s recipes/computer", s.Image, s.Image)
	}
	s.stopAll(ctx)
	if _, err := s.docker(ctx, nil, "network", "inspect", "-f", "{{.Id}}", s.Name); err != nil {
		// Desktops on this network cannot reach each other.
		if _, err := s.docker(ctx, nil, "network", "create", "--label", s.label(), "-o", "com.docker.network.bridge.enable_icc=false", s.Name); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) stopAll(ctx context.Context) {
	out, _ := s.docker(ctx, nil, "ps", "-aq", "--filter", "label="+s.label())
	if ids := strings.Fields(string(out)); len(ids) > 0 {
		_, _ = s.docker(ctx, nil, append([]string{"stop", "-t", "15"}, ids...)...)
		_, _ = s.docker(ctx, nil, append([]string{"rm", "-f"}, ids...)...)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.desktops {
		d.awake, d.snapshot = false, ""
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
	mux.HandleFunc("GET /v1/computers/{id}/screen/stream", s.check(s.screenStream))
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

// check lets a request with the key and a good id through.
func (s *Server) check(next func(w http.ResponseWriter, r *http.Request, d *desktop)) http.HandlerFunc {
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
		r.Body = http.MaxBytesReader(w, r.Body, fileMaxSize)
		next(w, r, s.desktopOf(id))
	}
}

// guard is check, and it holds the desktop for the one request.
func (s *Server) guard(next func(w http.ResponseWriter, r *http.Request, d *desktop)) http.HandlerFunc {
	return s.check(func(w http.ResponseWriter, r *http.Request, d *desktop) {
		d.mu.Lock()
		defer d.mu.Unlock()
		next(w, r, d)
	})
}

func (s *Server) state(w http.ResponseWriter, r *http.Request, d *desktop) {
	if r.Method != http.MethodGet {
		sendJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	out := map[string]string{"state": "asleep", "url": "", "title": ""}
	if d.awake && !s.running(ctx, d) {
		d.awake = false
	}
	switch {
	case d.awake:
		out["state"] = "awake"
		if page, err := s.pageText(ctx, d); err == nil {
			out["url"], out["title"] = page.URL, page.Title
		}
	case !s.hasHome(ctx, d):
		out["state"] = "none"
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
	raw, err := s.run(ctx, d, nil, "sh", "-c", "scrot -o -q 60 /run/user/1000/screen.jpg && cat /run/user/1000/screen.jpg")
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(raw)
}

// frames runs in the desktop. It writes the size of a picture and then the
// picture each time the screen changes, and a line with 0 now and then, so
// that it ends when its reader is gone.
const frames = `cd "$XDG_RUNTIME_DIR" || exit 1
new=frame.$$.jpg; old=sent.$$.jpg; quiet=0
trap 'rm -f "$new" "$old"' EXIT
while :; do
  scrot -o -q 60 "$new" 2>/dev/null || exit 0
  if cmp -s "$new" "$old"; then
    quiet=$((quiet + 1))
    if [ "$quiet" -ge 12 ]; then quiet=0; echo 0 || exit 0; fi
  else
    cp "$new" "$old"; quiet=0
    stat -c %s "$old" || exit 0
    cat "$old" || exit 0
  fi
  sleep 0.25
done`

// screenStream sends the screen as a multipart stream: one JPEG part each
// time the screen changes. It holds no lock, so a bot acts while a person
// watches.
func (s *Server) screenStream(w http.ResponseWriter, r *http.Request, d *desktop) {
	d.mu.Lock()
	awake := d.awake
	d.mu.Unlock()
	if !awake {
		fail(w, refusal("the computer sleeps"))
		return
	}
	cmd := exec.CommandContext(r.Context(), "docker", "exec", d.name, "sh", "-c", frames)
	out, err := cmd.StdoutPipe()
	if err != nil {
		fail(w, err)
		return
	}
	if err := cmd.Start(); err != nil {
		fail(w, err)
		return
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	in := bufio.NewReader(out)
	// A browser shows a picture when it has read the head of the part after
	// it, so that head goes out with the picture and not with the next one.
	const partHead = "--frame\r\nContent-Type: image/jpeg\r\n\r\n"
	if _, err := w.Write([]byte(partHead)); err != nil {
		return
	}
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return
		}
		size, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil || size < 0 || size > 16<<20 {
			return
		}
		d.mu.Lock()
		still := d.awake
		if still {
			d.lastUse = time.Now()
		}
		d.mu.Unlock()
		if !still {
			return
		}
		if size == 0 {
			continue
		}
		if _, err := io.CopyN(w, in, int64(size)); err != nil {
			return
		}
		if _, err := w.Write([]byte("\r\n" + partHead)); err != nil || rc.Flush() != nil {
			return
		}
	}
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
// person. The file work runs in a container of the person, so a link in
// the folder gives no file of another person.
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
	if d.awake || s.hasHome(ctx, d) {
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
	if r.Method == http.MethodGet && !d.awake && !s.hasHome(ctx, d) {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		out, err := s.run(ctx, d, nil, "sh", "-c", `[ -f "$1" ] && head -c 33554433 -- "$1"`, "sh", path)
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
