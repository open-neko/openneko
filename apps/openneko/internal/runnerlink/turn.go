package runnerlink

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"

	"github.com/open-neko/openneko/apps/ax-harness/keydoor"
)

// Turn is core's end of one turn on a runner service. It reads and writes
// protocol lines as the serve socket does. It sends the turn's folders after
// the start frame and the folder changes before each tool answer, and it
// applies the runner's folder changes before it passes on the next line.
type Turn struct {
	link *Link
	tree *Tree
	out  *io.PipeReader
	mu   sync.Mutex
}

// DialTurn starts one turn on the runner service: start is the start frame,
// and door answers the turn's key door calls.
func DialTurn(ctx context.Context, base, secret string, start []byte, door http.Handler) (*Turn, error) {
	var head struct {
		Environ   []string          `json:"environ"`
		ModelKeys map[string]string `json:"model_keys"`
	}
	if err := json.Unmarshal(start, &head); err != nil {
		return nil, err
	}
	link, err := Dial(ctx, base, secret)
	if err != nil {
		return nil, err
	}
	t := &Turn{link: link, tree: NewTree(Folders(head.Environ))}
	fail := func(err error) (*Turn, error) {
		_ = link.Close()
		return nil, err
	}
	if _, err := link.Turn.Write(append(append([]byte{}, start...), '\n')); err != nil {
		return fail(err)
	}
	if err := t.tree.Send(t.frame); err != nil {
		return fail(err)
	}
	if err := t.frame(Frame{Type: frameFilesEnd}); err != nil {
		return fail(err)
	}
	var tokens []string
	for _, v := range head.ModelKeys {
		if keydoor.IsToken(v) {
			tokens = append(tokens, v)
		}
	}
	if door != nil {
		ServeDoor(link, door, tokens)
	}
	r, w := io.Pipe()
	t.out = r
	go t.read(w)
	return t, nil
}

func (t *Turn) frame(f Frame) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	_, err = t.link.Turn.Write(append(b, '\n'))
	return err
}

func (t *Turn) read(w *io.PipeWriter) {
	rd := bufio.NewReaderSize(t.link.Turn, 64<<10)
	for {
		line, err := readLine(rd, MaxLine)
		if err != nil {
			_ = w.Close()
			return
		}
		switch frameType(line) {
		case frameFile, frameGone:
			var f Frame
			err := json.Unmarshal(line, &f)
			if err == nil {
				err = t.tree.Apply(f)
			}
			if err != nil {
				_ = writeExit(w, "OpenNeko refused a file that the agent runner sent: "+err.Error())
				_ = w.Close()
				_ = t.link.Close()
				return
			}
			continue
		}
		if _, err := w.Write(append(line, '\n')); err != nil {
			return
		}
	}
}

func (t *Turn) Read(p []byte) (int, error) { return t.out.Read(p) }

// Write takes whole protocol lines. Before a tool answer, it sends the
// folder changes of core.
func (t *Turn) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if frameType(p) == "mcp" {
		if err := t.tree.Send(t.frame); err != nil {
			return 0, err
		}
	}
	return t.link.Turn.Write(p)
}

func (t *Turn) Close() error {
	_ = t.out.Close()
	return t.link.Close()
}
