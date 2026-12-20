package statestore

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	skippedRow     = "state_sync_skipped"
	skippedLimit   = 200
	skippedTimeout = 5 * time.Second
)

func skippedKey(folder, rel string) string { return folder + "/" + rel }

func (f *Folders) noteSkipped(ctx context.Context, folder, rel string, cause error) {
	log.Printf("[shared-folders] %s/%s passed over: %v", folder, rel, cause)
	reason := cause.Error()
	if len(reason) > 300 {
		reason = reason[:300]
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), skippedTimeout)
	defer cancel()
	f.loadSkipped(ctx)
	f.skipped[skippedKey(folder, rel)] = true
	_, err := f.Pool.Exec(ctx, `insert into install_state (name, value) values ($1, jsonb_build_object($2::text, $3::text))
		on conflict (name) do update set value = case
			when install_state.value ? $2 or (select count(*) from jsonb_object_keys(install_state.value)) < $4
			then install_state.value || excluded.value else install_state.value end,
			updated_at = now()`, skippedRow, skippedKey(folder, rel), reason, skippedLimit)
	if err != nil {
		log.Printf("[shared-folders] the passed-over file was not recorded: %v", err)
	}
}

func (f *Folders) loadSkipped(ctx context.Context) {
	if f.skipped != nil {
		return
	}
	f.skipped = map[string]bool{}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), skippedTimeout)
	defer cancel()
	if list, err := SkippedFiles(ctx, f.Pool); err == nil {
		for k := range list {
			f.skipped[k] = true
		}
	}
}

func (f *Folders) clearSkipped(ctx context.Context, folder, rel string) {
	f.loadSkipped(ctx)
	key := skippedKey(folder, rel)
	if !f.skipped[key] {
		return
	}
	delete(f.skipped, key)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), skippedTimeout)
	defer cancel()
	_, _ = f.Pool.Exec(ctx, `update install_state set value = value - $2::text, updated_at = now()
		where name = $1 and value ? $2`, skippedRow, key)
}

// SkippedFiles lists the shared files that a copy could not write and
// passed over, with the cause of each.
func SkippedFiles(ctx context.Context, pool *pgxpool.Pool) (map[string]string, error) {
	var raw []byte
	err := pool.QueryRow(ctx, `select value from install_state where name = $1`, skippedRow).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}
