// Package gjhost runs the DeepORG engines of openneko serve.
package gjhost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/dosco/graphjin/serv/v3"

	"github.com/open-neko/openneko/apps/ax-harness/ownacl"
)

const (
	RestartFile    = ".openneko-graphjin-restart"
	RestartAckFile = ".openneko-graphjin-restart-ack"
	PingFile       = ".openneko-graphjin-supervisor-ping"
	PingAckFile    = ".openneko-graphjin-supervisor-ping-ack"
	StateFile      = ".openneko-graphjin-state"
	staleAgentKey  = ".openneko-graphjin-agent-key"
)

const engineWriteTimeout = 10 * time.Minute

type instance struct {
	gj   *serv.HttpService
	srv  *http.Server
	done chan error
}

// Serve runs one DeepORG engine on addr ("unix:/path" or host:port) until
// ctx ends or the engine stops. DeepORG's own Fatal calls end the process.
func Serve(ctx context.Context, configFile, addr string, store Store, log io.Writer) error {
	stopTelemetry, err := startTelemetry(ctx)
	if err != nil {
		return err
	}
	defer func() {
		flush, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		stopTelemetry(flush)
	}()
	in, err := start(configFile, addr, store, log)
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		stop(in, time.Second)
		return nil
	case err := <-in.done:
		stop(in, time.Second)
		if err == nil {
			err = errors.New("graphjin stopped")
		}
		return err
	}
}

func listen(addr string) (net.Listener, error) {
	if path, ok := strings.CutPrefix(addr, "unix:"); ok {
		if err := ownacl.SocketFolder(path); err != nil {
			return nil, err
		}
		_ = os.Remove(path)
		return net.Listen("unix", path)
	}
	return net.Listen("tcp", addr)
}

// ErrNoQueryEngine ends a start when DeepORG could not load the stored
// configuration. DeepORG logs the cause on a line with LoadFailedLine.
var ErrNoQueryEngine = errors.New("DeepORG could not load the configuration")

// LoadFailedLine is in the line that DeepORG logs with the cause.
const LoadFailedLine = "core initialization failed: "

// VersionLine starts the line that the child prints when it serves a
// stored configuration; the version follows it.
const VersionLine = "graphjin serves stored configuration version "

// LegacyFiles are the files of the file-based configuration. The first
// start from the store deletes them, because they hold the source logins.
var LegacyFiles = []string{"agentic.yml", "secrets.enc.yml"}

// start runs DeepORG from the stored configuration. The folder of
// configFile holds DeepORG's spec, query and state files.
func start(configFile, addr string, store Store, log io.Writer) (*instance, error) {
	if !store.Set() {
		return nil, errors.New("DeepORG got no store login; openneko serve hands it over")
	}
	dir := filepath.Dir(configFile)
	conf, version, err := storedConfig(store, dir)
	if err != nil {
		return nil, err
	}
	if conf == nil {
		return nil, errors.New("the DeepORG store holds no configuration; the start step `openneko serve-init` writes it")
	}
	done := make(chan error, 1)
	opts := []serv.Option{serv.OptionSetConfigApplier(func() error {
		select {
		case done <- errStoredConfigChanged:
		default:
		}
		return nil
	})}
	gj, err := serv.NewGraphJinService(conf, opts...)
	if err != nil {
		return nil, err
	}
	// Outside production mode DeepORG comes up with no query engine when it
	// cannot load the configuration. Nothing answers then, so this is a
	// failed start.
	if gj.GetGraphJin() == nil {
		_ = gj.Close()
		return nil, ErrNoQueryEngine
	}
	mux := http.NewServeMux()
	if err := gj.Attach(mux); err != nil {
		_ = gj.Close()
		return nil, err
	}
	ln, err := listen(addr)
	if err != nil {
		_ = gj.Close()
		return nil, err
	}
	// A data request can take minutes on a warehouse source, so the write
	// timeout is longer than upstream's 10 seconds.
	srv := &http.Server{
		Handler:           withTraceContext(withoutAccountRoutes(mux)),
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      engineWriteTimeout,
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	in := &instance{gj: gj, srv: srv, done: done}
	go func() {
		err := srv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		select {
		case in.done <- err:
		default:
		}
	}()
	for _, name := range LegacyFiles {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) && log != nil {
			fmt.Fprintf(log, "delete the old config file %s: %v\n", name, err)
		}
	}
	if log != nil {
		fmt.Fprintf(log, "%s%s\ngraphjin listening on %s\n", VersionLine, version, ln.Addr())
	}
	return in, nil
}

// accountRoutes are DeepORG's routes for its own admin, invites, people
// and model. OpenNeko holds the accounts, so DeepORG gets none.
var accountRoutes = []string{"/api/v1/setup/admin", "/api/v1/setup/invite", "/api/v1/setup/invites", "/api/v1/setup/people", "/api/v1/setup/model"}

func withoutAccountRoutes(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimRight(r.URL.Path, "/")
		for _, route := range accountRoutes {
			if path == route || strings.HasPrefix(path, route+"/") {
				http.NotFound(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func stop(in *instance, drain time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), drain)
	defer cancel()
	_ = in.srv.Shutdown(ctx)
	_ = in.gj.Close()
}

func readToken(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func writeAtomic(path string, data []byte) error {
	tmp := fmt.Sprintf("%s.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o660); err != nil {
		return err
	}
	var err error
	// On Windows a rename onto a file that a reader holds open fails for a moment.
	for range 20 {
		if err = os.Rename(tmp, path); err == nil {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = os.Remove(tmp)
	return err
}

// Version reports the serv/v3 module version linked into the binary.
func Version() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == "github.com/dosco/graphjin/serv/v3" {
				return strings.TrimPrefix(dep.Version, "v")
			}
		}
	}
	return "unknown"
}
