package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/open-neko/neko/apps/openneko/internal/demoapi"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
	"github.com/open-neko/neko/apps/openneko/internal/webfront"
)

// demoAPIRoles are the token roles of people, bots and workflows. Each call
// still waits for a person's approval.
var demoAPIRoles = []string{"admin", "member", "service"}

// runDemoAPISourceSeed registers the demo operations API in the DeepORG
// store, once for each install. serve-init must have filled the store.
func runDemoAPISourceSeed(ctx context.Context, out io.Writer) error {
	gjConfig := strings.TrimSpace(os.Getenv("OPENNEKO_GRAPHJIN_CONFIG"))
	if gjConfig == "" {
		return errors.New("OPENNEKO_GRAPHJIN_CONFIG must name the DeepORG config in its folder")
	}
	baseURL := strings.TrimRight(envOr("OPENNEKO_DEMO_API_URL", "http://demo-api:8080"), "/")
	admin, err := defaultConn()
	if err != nil {
		return err
	}
	orgID, _, err := bootstrapOrg(ctx, admin)
	if err != nil {
		return fmt.Errorf("find the organization: %w", err)
	}
	pool, err := pgxpool.New(ctx, admin.DSN())
	if err != nil {
		return err
	}
	defer pool.Close()
	store, err := gjstore.Open(ctx, pool, admin, "", filepath.Dir(gjConfig), orgID)
	if err != nil {
		return err
	}
	store.Reloaded = nil
	added, err := webfront.RegisterManagedAPISource(ctx, pool, store, orgID, "openneko seed", webfront.ManagedAPISource{
		Name: demoapi.SourceName, Spec: demoapi.Spec, BaseURL: baseURL, Operations: demoapi.Operations, Roles: demoAPIRoles,
	})
	if err != nil {
		return fmt.Errorf("register the demo operations API: %w", err)
	}
	if added {
		fmt.Fprintf(out, "[seed-adventureworks] registered the %s API source at %s\n", demoapi.SourceName, baseURL)
	} else {
		fmt.Fprintf(out, "[seed-adventureworks] the %s API source was registered before; leaving it unchanged\n", demoapi.SourceName)
	}
	return nil
}
