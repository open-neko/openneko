package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/open-neko/neko/apps/openneko/internal/confine"
	"github.com/open-neko/neko/apps/openneko/internal/webfront"

	"github.com/open-neko/openneko/apps/ax-harness/keydoor"
	"github.com/open-neko/openneko/apps/ax-harness/serve"
)

// agentPeerRefused, when set, names the processes that may not use the
// agent socket.
var agentPeerRefused func(pid int) bool

func serveAgentTurns(ctx context.Context, out io.Writer, socket string, maxTurns int, start turnHostStart, confinement, network confine.State) (<-chan error, error) {
	srv, err := agentServer(out, socket, maxTurns, start, confinement, network)
	if err != nil {
		return nil, err
	}
	ln, err := serve.Listen(socket)
	if err != nil {
		return nil, err
	}
	srv.RefusePeer = agentPeerRefused
	done := make(chan error, 1)
	go func() {
		err := srv.Serve(ctx, ln)
		_ = os.Remove(socket)
		done <- err
	}()
	return done, nil
}

// agentServer is the part of serve that runs agent turns. socket places the
// key door socket when OPENNEKO_KEY_DOOR_SOCKET is empty.
func agentServer(out io.Writer, socket string, maxTurns int, start turnHostStart, confinement, network confine.State) (*serve.Server, error) {
	box := start.sandbox
	if err := box.Check(); err != nil {
		return nil, err
	}
	if socket != "" {
		fmt.Fprintf(out, "openneko serve runs agent turns on %s\n", socket)
	}
	if box.Enabled() {
		fmt.Fprintf(out, "agent terminal commands go to the sandbox at %s\n", box.URL)
		if socket != "" && box.SharesFolder(socket) {
			fmt.Fprintf(out, "warning: the sandbox socket is in the folder of %s; give the sandbox a socket folder of its own (INSTALL.md, \"Sandbox\")\n", socket)
		}
	} else {
		fmt.Fprintln(out, "agent terminal is off: no sandbox URL")
	}
	names := serve.KeyEnvNames(os.Environ())
	if len(names) > 0 {
		fmt.Fprintf(out, "warning: openneko serve drops %s from its environment; model keys, database URLs and the secret key belong to openneko web (INSTALL.md, \"Model keys\")\n", strings.Join(names, ", "))
		for _, name := range names {
			_ = os.Unsetenv(name)
		}
	}
	door := keydoor.SocketPath(os.Getenv, socket)
	keydoor.SetSocket(door)
	fmt.Fprintf(out, "openneko serve reaches the model providers through the key door at %s\n", door)
	state, _ := json.Marshal(confinement)
	networkState, _ := json.Marshal(network)
	runnerState, turnsOff := runnerConfinement(out)
	runnerJSON, _ := json.Marshal(runnerState)
	runner, runnerEnv, err := agentRunner()
	if err != nil {
		return nil, err
	}
	if runner != nil {
		fmt.Fprintln(out, "openneko serve runs each agent turn in an agent runner process of its own")
	}
	hostName, _ := os.Hostname()
	srv := &serve.Server{Getenv: os.Getenv, Host: hostName, HostID: start.hostID, Kernel: confine.Kernel(), Log: out, MaxTurns: maxTurns, Sandbox: box, RequireDoor: !webfront.Development(), KeyEnv: names, Confinement: state, NetworkConfinement: networkState,
		Runner: runner, RunnerEnv: runnerEnv, RunnerConfinement: runnerJSON, ConfineRunner: turnsOff == "", TurnsOff: turnsOff}
	if runner != nil && turnsOff == "" {
		srv.StartRunner = runnerStarter(out, webfront.AgentRunsDir())
	}
	return srv, nil
}
