package statestore

import (
	"context"
	"path"
	"time"

	"github.com/dosco/graphjin/core/v3/fstable"
	"github.com/jackc/pgx/v5"
)

const (
	cleanLockKey = "openneko.state_clean"
	cleanBatch   = 50
)

// Clean removes from the bucket each content that no file of the database
// names and that is older than grace, at most limit of them. It works in
// batches of cleanBatch and holds the clean lock alone only during a batch.
// A send holds the clean lock shared and checks its content in the bucket
// under it, so a clean never removes content that a send names. Clean stops
// when another clean holds the lock.
func (f *Folders) Clean(ctx context.Context, grace time.Duration, limit int) (int, error) {
	removed := 0
	cutoff := time.Now().Add(-grace)
	after := ""
	for removed < limit {
		entries, next, err := f.Store.List(ctx, fstable.ListOpts{Prefix: "blobs/", After: after})
		if err != nil {
			return removed, err
		}
		var old []string
		for _, e := range entries {
			if !e.ModifiedAt.IsZero() && !e.ModifiedAt.After(cutoff) {
				old = append(old, e.Key)
			}
		}
		for len(old) > 0 && removed < limit {
			n := min(cleanBatch, len(old), limit-removed)
			done, held, err := f.cleanBatch(ctx, old[:n])
			removed += done
			if err != nil || !held {
				return removed, err
			}
			old = old[n:]
		}
		if next == "" {
			break
		}
		after = next
	}
	return removed, nil
}

func (f *Folders) cleanBatch(ctx context.Context, keys []string) (removed int, held bool, err error) {
	err = pgx.BeginFunc(ctx, f.Pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `select pg_try_advisory_xact_lock(hashtextextended($1, 0))`, cleanLockKey).Scan(&held); err != nil || !held {
			return err
		}
		sums := make([]string, len(keys))
		for i, k := range keys {
			sums[i] = path.Base(k)
		}
		rows, err := tx.Query(ctx, `select distinct sha256 from state_file where not deleted and sha256 = any($1)`, sums)
		if err != nil {
			return err
		}
		named := map[string]bool{}
		var sum string
		if _, err := pgx.ForEachRow(rows, []any{&sum}, func() error { named[sum] = true; return nil }); err != nil {
			return err
		}
		for _, k := range keys {
			if named[path.Base(k)] {
				continue
			}
			if err := f.Store.Delete(ctx, k); err != nil {
				return err
			}
			removed++
		}
		return nil
	})
	return removed, held, err
}
