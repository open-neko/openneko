// Package runnerlink carries agent turns between core and an agent runner
// service in another container. One WebSocket connection carries one turn:
// the turn protocol of serve, the files of the turn's folders, and the key
// door calls of that turn. Both sides prove the shared runner secret, and
// the secret never goes over the network.
package runnerlink

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/open-neko/neko/apps/openneko/internal/secretenv"
)

const (
	URLEnv    = "OPENNEKO_RUNNER_URL"
	SecretEnv = "OPENNEKO_RUNNER_SECRET"
	AddrEnv   = "OPENNEKO_RUNNER_ADDR"
	TurnPath  = "/internal/runner/turn"

	timeHeader  = "X-OpenNeko-Runner-Time"
	nonceHeader = "X-OpenNeko-Runner-Nonce"
	proofHeader = "X-OpenNeko-Runner-Proof"
	maxSkew     = 2 * time.Minute
	dialTimeout = 15 * time.Second
	pingEvery   = 20 * time.Second
	pingTimeout = 15 * time.Second

	chunkBytes = 256 << 10
	queueDepth = 64

	channelTurn byte = 't'
	channelDoor byte = 'd'
)

// URL is OPENNEKO_RUNNER_URL: the agent runner service of core. Empty keeps
// the runner in the same instance.
func URL() string { return strings.TrimSpace(os.Getenv(URLEnv)) }

// Secret is OPENNEKO_RUNNER_SECRET, the secret that core and the runner
// service share.
func Secret() string { return strings.TrimSpace(secretenv.Get(SecretEnv)) }

// Remote tells whether core sends its agent turns to a runner service.
func Remote() bool { return URL() != "" }

// ErrRefused is the answer to a side that does not prove the secret.
var ErrRefused = errors.New("the other side did not prove the runner secret")

func sign(secret, side, stamp, nonce string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("openneko-runner\n" + side + "\n" + stamp + "\n" + nonce))
	return hex.EncodeToString(mac.Sum(nil))
}

// Guard accepts the connections of core on the runner service. Each
// connection gets a fresh challenge, and both proofs cover it, so a proof
// that someone saw on another connection opens nothing.
type Guard struct {
	secret string
}

func NewGuard(secret string) *Guard { return &Guard{secret: secret} }

func timely(stamp, nonce string) bool {
	sec, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || len(nonce) < 32 || len(nonce) > 128 {
		return false
	}
	d := time.Since(time.Unix(sec, 0))
	return d <= maxSkew && d >= -maxSkew
}

func randomHex() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Accept proves the secret to core and opens the link. It writes the
// refusal itself.
func (g *Guard) Accept(w http.ResponseWriter, r *http.Request) (*Link, error) {
	stamp, nonce := r.Header.Get(timeHeader), r.Header.Get(nonceHeader)
	want := sign(g.secret, "core", stamp, nonce)
	if g.secret == "" || !hmac.Equal([]byte(want), []byte(r.Header.Get(proofHeader))) || !timely(stamp, nonce) {
		http.Error(w, "the caller did not prove the runner secret", http.StatusUnauthorized)
		return nil, ErrRefused
	}
	w.Header().Set(proofHeader, sign(g.secret, "runner", stamp, nonce))
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return nil, err
	}
	challenge, err := randomHex()
	if err != nil {
		_ = ws.CloseNow()
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), dialTimeout)
	defer cancel()
	if err := ws.Write(ctx, websocket.MessageBinary, []byte(challenge)); err != nil {
		_ = ws.CloseNow()
		return nil, err
	}
	_, got, err := ws.Read(ctx)
	if err != nil || !hmac.Equal(got, []byte(sign(g.secret, "core-bind", stamp, nonce+challenge))) {
		_ = ws.Close(websocket.StatusPolicyViolation, "the caller did not prove the runner secret")
		return nil, ErrRefused
	}
	if err := ws.Write(ctx, websocket.MessageBinary, []byte(sign(g.secret, "runner-bind", stamp, nonce+challenge))); err != nil {
		_ = ws.CloseNow()
		return nil, err
	}
	return newLink(ws), nil
}

// Dial opens a link to the runner service at base and checks that the
// service proves the secret.
func Dial(ctx context.Context, base, secret string) (*Link, error) {
	if secret == "" {
		return nil, fmt.Errorf("%s needs %s", URLEnv, SecretEnv)
	}
	nonce, err := randomHex()
	if err != nil {
		return nil, err
	}
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	h := http.Header{}
	h.Set(timeHeader, stamp)
	h.Set(nonceHeader, nonce)
	h.Set(proofHeader, sign(secret, "core", stamp, nonce))
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	ws, res, err := websocket.Dial(dctx, strings.TrimRight(base, "/")+TurnPath, &websocket.DialOptions{HTTPHeader: h, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		if res != nil && res.StatusCode == http.StatusUnauthorized {
			return nil, ErrRefused
		}
		return nil, fmt.Errorf("the agent runner service does not answer: %w", err)
	}
	if !hmac.Equal([]byte(res.Header.Get(proofHeader)), []byte(sign(secret, "runner", stamp, nonce))) {
		_ = ws.CloseNow()
		return nil, ErrRefused
	}
	_, challenge, err := ws.Read(dctx)
	if err != nil || len(challenge) != 64 {
		_ = ws.CloseNow()
		return nil, ErrRefused
	}
	bound := nonce + string(challenge)
	if err := ws.Write(dctx, websocket.MessageBinary, []byte(sign(secret, "core-bind", stamp, bound))); err != nil {
		_ = ws.CloseNow()
		return nil, ErrRefused
	}
	_, proof, err := ws.Read(dctx)
	if err != nil || !hmac.Equal(proof, []byte(sign(secret, "runner-bind", stamp, bound))) {
		_ = ws.CloseNow()
		return nil, ErrRefused
	}
	return newLink(ws), nil
}

// Link is one connection between core and the runner service. Turn carries
// the turn protocol and the folder files; Door carries the key door calls.
type Link struct {
	ws     *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
	Turn   *Channel
	Door   *Channel
}

func newLink(ws *websocket.Conn) *Link {
	ws.SetReadLimit(chunkBytes + 1)
	ctx, cancel := context.WithCancel(context.Background())
	l := &Link{ws: ws, ctx: ctx, cancel: cancel}
	l.Turn = &Channel{link: l, id: channelTurn, in: make(chan []byte, queueDepth)}
	l.Door = &Channel{link: l, id: channelDoor, in: make(chan []byte, queueDepth)}
	go l.read()
	go l.ping()
	return l
}

// ping keeps a quiet link open through the idle limits of load balancers,
// and ends the link when the other side stops answering.
func (l *Link) ping() {
	tick := time.NewTicker(pingEvery)
	defer tick.Stop()
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-tick.C:
		}
		ctx, cancel := context.WithTimeout(l.ctx, pingTimeout)
		err := l.ws.Ping(ctx)
		cancel()
		if err != nil {
			_ = l.Close()
			return
		}
	}
}

func (l *Link) read() {
	defer close(l.Door.in)
	defer close(l.Turn.in)
	defer l.cancel()
	for {
		_, data, err := l.ws.Read(l.ctx)
		if err != nil || len(data) == 0 {
			return
		}
		var ch *Channel
		switch data[0] {
		case channelTurn:
			ch = l.Turn
		case channelDoor:
			ch = l.Door
		default:
			return
		}
		select {
		case ch.in <- data[1:]:
		case <-l.ctx.Done():
			return
		}
	}
}

// Context ends when the link closes.
func (l *Link) Context() context.Context { return l.ctx }

// Close ends the link and both channels.
func (l *Link) Close() error {
	l.cancel()
	return l.ws.CloseNow()
}

// Channel is one direction pair of a link, as a net.Conn. Deadlines are not
// kept; closing the link ends a read or a write.
type Channel struct {
	link *Link
	id   byte
	in   chan []byte
	buf  []byte
	wmu  sync.Mutex
}

func (c *Channel) Read(p []byte) (int, error) {
	if len(c.buf) == 0 {
		b, ok := <-c.in
		if !ok {
			return 0, io.EOF
		}
		c.buf = b
	}
	n := copy(p, c.buf)
	c.buf = c.buf[n:]
	return n, nil
}

func (c *Channel) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	written := 0
	for written < len(p) {
		end := min(len(p), written+chunkBytes)
		msg := make([]byte, 0, end-written+1)
		msg = append(append(msg, c.id), p[written:end]...)
		if err := c.link.ws.Write(c.link.ctx, websocket.MessageBinary, msg); err != nil {
			return written, err
		}
		written = end
	}
	return written, nil
}

// Close of the turn channel ends the link. The door channel ends with the
// link only, so a door call that fails cannot end the turn.
func (c *Channel) Close() error {
	if c.id == channelTurn {
		return c.link.Close()
	}
	return nil
}

func (c *Channel) LocalAddr() net.Addr              { return linkAddr{} }
func (c *Channel) RemoteAddr() net.Addr             { return linkAddr{} }
func (c *Channel) SetDeadline(time.Time) error      { return nil }
func (c *Channel) SetReadDeadline(time.Time) error  { return nil }
func (c *Channel) SetWriteDeadline(time.Time) error { return nil }

type linkAddr struct{}

func (linkAddr) Network() string { return "runnerlink" }
func (linkAddr) String() string  { return "runnerlink" }
