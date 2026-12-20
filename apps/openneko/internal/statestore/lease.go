package statestore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// HoldLease runs start each time this copy takes the named lease, and ends
// the context it gave start when the copy loses the lease. The lease is a
// row in install_state that the holder renews every interval; it ends three
// intervals after the last renewal. Each step is one statement, so the
// lease works behind a pooler in transaction mode. HoldLease returns when
// ctx ends.
func HoldLease(ctx context.Context, pool *pgxpool.Pool, name string, every time.Duration, start func(context.Context)) {
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	holder := hex.EncodeToString(id)
	row := "lease:" + name
	for {
		if takeLease(ctx, pool, row, holder, 3*every) {
			runCtx, cancel := context.WithCancel(ctx)
			start(runCtx)
			keepLease(ctx, pool, row, holder, every)
			cancel()
			end, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_, _ = pool.Exec(end, `delete from install_state where name = $1 and value->>'holder' = $2`, row, holder)
			done()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func takeLease(ctx context.Context, pool *pgxpool.Pool, row, holder string, ttl time.Duration) bool {
	tag, err := pool.Exec(ctx, `insert into install_state (name, value, updated_at) values ($1, jsonb_build_object('holder', $2::text), now())
		on conflict (name) do update set value = excluded.value, updated_at = now()
		where install_state.value->>'holder' = $2 or install_state.updated_at < now() - make_interval(secs => $3)`,
		row, holder, ttl.Seconds())
	return err == nil && tag.RowsAffected() == 1
}

// keepLease renews the lease every interval. It returns when ctx ends or
// a renewal fails.
func keepLease(ctx context.Context, pool *pgxpool.Pool, row, holder string, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		renewCtx, cancel := context.WithTimeout(ctx, every)
		tag, err := pool.Exec(renewCtx, `update install_state set updated_at = now() where name = $1 and value->>'holder' = $2`, row, holder)
		cancel()
		if err != nil || tag.RowsAffected() != 1 {
			return
		}
	}
}
