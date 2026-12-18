package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/spf13/cobra"

	"github.com/open-neko/neko/apps/openneko/internal/db"
	"github.com/open-neko/neko/apps/openneko/internal/demoapi"
	"github.com/open-neko/neko/apps/openneko/internal/native"
)

func newDemoAPICmd() *cobra.Command {
	var addr string
	cmd := &cobra.Command{
		Use:    "demo-api",
		Short:  "Serve the operations API of the AdventureWorks demo",
		Long:   "Serve the operations API of the AdventureWorks demo. It writes purchase orders, work orders and stock moves into the AdventureWorks database (PGHOST, PGPORT, PGUSER, PGPASSWORD, ADVENTUREWORKS_DB) and keeps messages in its demo outbox. It sends nothing out.",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			target := db.ConnConfig{
				Host:     envOr("PGHOST", "localhost"),
				Port:     envInt("PGPORT", 5432),
				User:     envOr("PGUSER", "postgres"),
				Password: envOr("PGPASSWORD", "postgres"),
				Database: envOr("ADVENTUREWORKS_DB", "adventureworks"),
				SSLMode:  envOr("PGSSLMODE", "disable"),
			}
			ctx, stop := native.NotifyStop(cmd.Context())
			defer stop()
			pool, err := pgxpool.New(ctx, target.DSN())
			if err != nil {
				return err
			}
			defer pool.Close()
			if err := demoapi.EnsureSchema(ctx, pool); err != nil {
				return fmt.Errorf("prepare the demo outbox: %w", err)
			}
			srv := &http.Server{Addr: addr, Handler: (&demoapi.Server{DB: pool}).Handler(), ReadHeaderTimeout: 10 * time.Second}
			go func() {
				<-ctx.Done()
				shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = srv.Shutdown(shut)
			}()
			fmt.Fprintf(cmd.OutOrStdout(), "demo operations API listens on %s\n", addr)
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&addr, "addr", envOr("OPENNEKO_DEMO_API_ADDR", ":8080"), "Address to listen on")
	return cmd
}
