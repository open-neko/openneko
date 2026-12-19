package statestore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// HoldLease runs start each time this copy takes the named lease, and ends
// the context it gave start when the copy loses the lease. Postgres keeps
// the lease as a session lock on a connection of its own, so the lease ends
// when the copy stops or loses that connection. Another copy then takes it
// within every. HoldLease returns when ctx ends.
func HoldLease(ctx context.Context, pool *pgxpool.Pool, name string, every time.Duration, start func(context.Context)) {
	for {
		conn, held := takeLease(ctx, pool, name)
		if held {
			runCtx, cancel := context.WithCancel(ctx)
			start(runCtx)
			keepLease(ctx, conn, every)
			cancel()
		}
		if conn != nil {
			closeCtx, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = conn.Close(closeCtx)
			done()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func takeLease(ctx context.Context, pool *pgxpool.Pool, name string) (*pgx.Conn, bool) {
	conn, err := pgx.ConnectConfig(ctx, pool.Config().ConnConfig.Copy())
	if err != nil {
		return nil, false
	}
	var held bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock(hashtextextended($1, 0))`, "openneko.lease:"+name).Scan(&held); err != nil {
		return conn, false
	}
	return conn, held
}

// keepLease returns when ctx ends or the lease's connection stops answering.
func keepLease(ctx context.Context, conn *pgx.Conn, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		pingCtx, cancel := context.WithTimeout(ctx, every)
		err := conn.Ping(pingCtx)
		cancel()
		if err != nil {
			return
		}
	}
}
