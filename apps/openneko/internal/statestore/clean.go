package statestore

import (
	"context"
	"path"
	"time"

	"github.com/dosco/graphjin/core/v3/fstable"
	"github.com/jackc/pgx/v5"
)

const cleanLockKey = "openneko.state_clean"

// Clean removes from the bucket each content that no file of the database
// names and that is older than grace, at most limit of them. A send holds
// the clean lock shared and checks its content in the bucket under it, so a
// clean never removes content that a send names. Clean does nothing while
// another clean runs.
func (f *Folders) Clean(ctx context.Context, grace time.Duration, limit int) (int, error) {
	removed := 0
	err := pgx.BeginFunc(ctx, f.Pool, func(tx pgx.Tx) error {
		var locked bool
		if err := tx.QueryRow(ctx, `select pg_try_advisory_xact_lock(hashtextextended($1, 0))`, cleanLockKey).Scan(&locked); err != nil || !locked {
			return err
		}
		rows, err := tx.Query(ctx, `select distinct sha256 from state_file where not deleted and sha256 <> ''`)
		if err != nil {
			return err
		}
		named := map[string]bool{}
		var sum string
		if _, err := pgx.ForEachRow(rows, []any{&sum}, func() error { named[sum] = true; return nil }); err != nil {
			return err
		}
		cutoff := time.Now().Add(-grace)
		after := ""
		for removed < limit {
			entries, next, err := f.Store.List(ctx, fstable.ListOpts{Prefix: "blobs/", After: after})
			if err != nil {
				return err
			}
			for _, e := range entries {
				if removed >= limit {
					break
				}
				if named[path.Base(e.Key)] || e.ModifiedAt.IsZero() || e.ModifiedAt.After(cutoff) {
					continue
				}
				if err := f.Store.Delete(ctx, e.Key); err != nil {
					return err
				}
				removed++
			}
			if next == "" {
				break
			}
			after = next
		}
		return nil
	})
	return removed, err
}
