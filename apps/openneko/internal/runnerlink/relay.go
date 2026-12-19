package runnerlink

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"golang.org/x/net/http2"

	"github.com/open-neko/neko/apps/openneko/internal/llm"
	"github.com/open-neko/openneko/apps/ax-harness/keydoor"
)

const maxServeLine = 33 << 20

// TurnServer runs the turns that the runner service gets. serve.Server is one.
type TurnServer interface {
	Handle(ctx context.Context, conn net.Conn)
}

// Service is the runner service: it takes each turn of core, writes the
// turn's files into a folder of its own, runs the turn there, and sends the
// changed files back before the end of the turn.
type Service struct {
	Guard *Guard
	Turns TurnServer
	// Root holds a folder for each running turn.
	Root string
	Door *DoorRouter
	Log  *log.Logger
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != TurnPath {
		http.NotFound(w, r)
		return
	}
	link, err := s.Guard.Accept(w, r)
	if err != nil {
		return
	}
	defer link.Close()
	if err := s.relay(link); err != nil && s.Log != nil {
		s.Log.Printf("agent runner service: a turn ended early: %v", err)
	}
}

func (s *Service) relay(link *Link) error {
	ctx := link.Context()
	rd := bufio.NewReaderSize(link.Turn, 64<<10)
	first, err := readLine(rd, MaxLine)
	if err != nil {
		return err
	}
	var head struct {
		Type      string            `json:"type"`
		Environ   []string          `json:"environ"`
		ModelKeys map[string]string `json:"model_keys"`
	}
	if json.Unmarshal(first, &head) != nil || (head.Type != "start" && head.Type != "status") {
		return writeExit(link.Turn, "the agent runner service takes a start or a status frame only")
	}
	near, far := net.Pipe()
	go s.Turns.Handle(ctx, far)
	defer near.Close()
	if head.Type == "status" {
		if _, err := near.Write(append(first, '\n')); err != nil {
			return err
		}
		_, err := io.Copy(link.Turn, near)
		return err
	}

	roots := Folders(head.Environ)
	dir, err := os.MkdirTemp(s.Root, "turn-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	local := make([]string, len(roots))
	for i := range roots {
		local[i] = filepath.Join(dir, "f"+strconv.Itoa(i))
		if err := os.MkdirAll(local[i], 0o755); err != nil {
			return err
		}
	}
	tree := NewTree(local)
	for {
		line, err := readLine(rd, MaxLine)
		if err != nil {
			return err
		}
		var f Frame
		if err := json.Unmarshal(line, &f); err != nil {
			return err
		}
		if f.Type == frameFilesEnd {
			break
		}
		if err := tree.Apply(f); err != nil {
			return writeExit(link.Turn, "the agent runner service refused a file of the turn: "+err.Error())
		}
	}
	paths := NewPaths(roots, local)
	if s.Door != nil {
		remove, err := s.Door.add(head.ModelKeys, link.Door)
		if err != nil {
			return err
		}
		defer remove()
	}
	var wmu sync.Mutex
	writeLine := func(line []byte) error {
		wmu.Lock()
		defer wmu.Unlock()
		_, err := link.Turn.Write(append(line, '\n'))
		return err
	}
	sendFrame := func(f Frame) error {
		b, err := json.Marshal(f)
		if err != nil {
			return err
		}
		return writeLine(b)
	}
	if _, err := near.Write(append(paths.ToRunner(first), '\n')); err != nil {
		return err
	}
	go func() {
		defer near.Close()
		for {
			line, err := readLine(rd, MaxLine)
			if err != nil {
				return
			}
			switch frameType(line) {
			case frameFile, frameGone:
				var f Frame
				if json.Unmarshal(line, &f) != nil || tree.Apply(f) != nil {
					return
				}
				continue
			}
			if _, err := near.Write(append(paths.ToRunner(line), '\n')); err != nil {
				return
			}
		}
	}()
	from := bufio.NewReaderSize(near, 64<<10)
	for {
		line, err := readLine(from, maxServeLine)
		if err != nil {
			return err
		}
		typ := frameType(line)
		if typ == "mcp" || typ == "exit" {
			if err := tree.Send(sendFrame); err != nil {
				return writeExit(link.Turn, "the agent runner service could not send the files of the turn: "+err.Error())
			}
		}
		if err := writeLine(paths.ToCore(line)); err != nil {
			return err
		}
		if typ == "exit" {
			return nil
		}
	}
}

func writeExit(w io.Writer, text string) error {
	code := 2
	b, _ := json.Marshal(struct {
		Type  string `json:"type"`
		Code  *int   `json:"code"`
		Error string `json:"error"`
	}{"exit", &code, text})
	_, err := w.Write(append(b, '\n'))
	if err == nil {
		err = errors.New(text)
	}
	return err
}

func readLine(r *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		line = append(line, chunk...)
		if len(line) > limit {
			return nil, fmt.Errorf("a line of more than %d MB", limit>>20)
		}
		if !isPrefix {
			return line, nil
		}
	}
}

// DoorRouter is the key door of the runner service. It sends each model call
// over the link of the turn whose token the call carries, so the call
// reaches the key door of the copy of core that started the turn.
type DoorRouter struct {
	mu    sync.Mutex
	turns map[string]*http2.ClientConn
}

func (d *DoorRouter) add(keys map[string]string, conn net.Conn) (func(), error) {
	cc, err := (&http2.Transport{AllowHTTP: true}).NewClientConn(conn)
	if err != nil {
		return nil, err
	}
	var tokens []string
	for _, v := range keys {
		if keydoor.IsToken(v) {
			tokens = append(tokens, v)
		}
	}
	d.mu.Lock()
	if d.turns == nil {
		d.turns = map[string]*http2.ClientConn{}
	}
	for _, t := range tokens {
		d.turns[t] = cc
	}
	d.mu.Unlock()
	return func() {
		d.mu.Lock()
		for _, t := range tokens {
			if d.turns[t] == cc {
				delete(d.turns, t)
			}
		}
		d.mu.Unlock()
		_ = cc.Close()
	}, nil
}

func (d *DoorRouter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	cc := d.turns[llm.DoorToken(r.Header)]
	d.mu.Unlock()
	if cc == nil {
		http.Error(w, "the key door refused the token", http.StatusUnauthorized)
		return
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = "http", keydoor.Host, keydoor.Host
		},
		Transport:     cc,
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
	}
	proxy.ServeHTTP(w, r)
}

// ServeDoor serves the key door of core for one turn on the door channel
// of its link. It refuses a token that the turn does not hold.
func ServeDoor(link *Link, door http.Handler, tokens []string) {
	allowed := map[string]bool{}
	for _, t := range tokens {
		allowed[t] = true
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed[llm.DoorToken(r.Header)] {
			http.Error(w, "the key door refused the token", http.StatusUnauthorized)
			return
		}
		door.ServeHTTP(w, r)
	})
	go (&http2.Server{}).ServeConn(link.Door, &http2.ServeConnOpts{Context: link.Context(), Handler: h, BaseConfig: &http.Server{}})
}
