package webfront

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/datarole"
	"github.com/open-neko/neko/apps/openneko/internal/gjhost"
)

// dataRole is the client of the data service; ok is false on a laptop,
// where core knows its DeepORG by address and by the shared folder.
func dataRole() (datarole.Client, bool) {
	c := datarole.Client{URL: strings.TrimSpace(os.Getenv("OPENNEKO_SERVE_URL")), Secret: datarole.Secret()}
	return c, c.Secret != ""
}

// DataRoleState reads the state of the DeepORG of the data service with
// the data secret; nil on a laptop.
func DataRoleState() func(ctx context.Context) (gjhost.State, error) {
	c, ok := dataRole()
	if !ok {
		return nil
	}
	return func(ctx context.Context) (gjhost.State, error) {
		st, found, err := c.State(ctx)
		if err == nil && !found {
			err = errors.New("the data service reports no DeepORG state")
		}
		return st, err
	}
}

// managesDataRoot tells whether endpoint is the DeepORG that this OpenNeko
// runs. With a data secret, the data service must also prove the secret.
func (a *API) managesDataRoot(ctx context.Context, endpoint string) bool {
	root := builtinDataRoot()
	if root == "" || !sameDataRoot(endpoint, root) {
		return false
	}
	c, ok := dataRole()
	if !ok {
		return true
	}
	_, _, err := c.State(ctx)
	return err == nil
}

func dataRunState(ctx context.Context, configFile string) *graphjinRunState {
	c, ok := dataRole()
	if !ok {
		return readGraphjinRunState(configFile)
	}
	st, found, err := c.State(ctx)
	if err != nil || !found {
		return nil
	}
	out := &graphjinRunState{State: st.State, Restarts: float64(st.Restarts)}
	if st.Reason != "" {
		out.Reason = strPtr(cutUTF16(redactSourceConfig(st.Reason).(string), 500))
	}
	if !st.Since.IsZero() {
		out.Since = strPtr(st.Since.UTC().Format(time.RFC3339Nano))
	}
	return out
}
