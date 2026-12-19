package statestore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/secrets"
)

// ErrNotEmpty stops a copy into shared stores that already hold state.
var ErrNotEmpty = errors.New("the shared stores already hold saved settings or files; add --replace to write over them")

// ErrNoLocalSettings stops a replace from an install with no saved settings.
var ErrNoLocalSettings = errors.New("this install has no saved settings in secrets.json, so --replace would clear the saved settings of the shared install, sign-in included; run the copy from the install that holds the settings, or add --replace-empty-settings to clear them")

// ErrSignInOff stops a replace that would turn sign-in off.
var ErrSignInOff = errors.New("the shared install has sign-in on and this install has none, so --replace would turn sign-in off: other computers would then need the setup key, and anyone on this computer would act as the administrator; set up the same sign-in on this install first, or add --allow-sign-in-off")

const (
	signInSection    = "signin"
	signInKey        = "PROVIDER"
	signInChangedKey = "CHANGED_AT"
)

// CopyOptions controls CopyLocal. Report gets each line of the plan of a
// replace before anything is written.
type CopyOptions struct {
	Replace       bool
	EmptySettings bool
	SignInOff     bool
	Report        func(line string)
	// SignInWorks tells whether the settings give a working sign-in. Nil
	// checks only that a provider is named.
	SignInWorks func(secrets.Store) bool
}

// Copied is what CopyLocal copied.
type Copied struct {
	Sections, Values int
	Folders          map[string]Moved
}

// CopyLocal copies the local secrets.json and the local folders into the
// shared stores. The secrets keep their seal; the shared store then seals
// the whole document again with the same key. With replace, the copy first
// checks that the key opens the saved settings, and then puts the local
// state in place of the shared state in one transaction. A replace from an
// install with no saved settings needs EmptySettings, and a replace that
// turns sign-in off needs SignInOff. It reads the result back at the end.
func (s *Shared) CopyLocal(ctx context.Context, dir string, opts CopyOptions) (Copied, error) {
	replace := opts.Replace
	out := Copied{Folders: map[string]Moved{}}
	names := make([]string, 0, len(s.Folders.List))
	for _, f := range s.Folders.List {
		names = append(names, f.Name)
	}
	var shared secrets.Store
	if replace {
		if _, err := s.Secrets.Load(dir); err != nil {
			return out, fmt.Errorf("the key of this install cannot open the saved settings in the database, so nothing was written: %w", err)
		}
		var err error
		if shared, err = secrets.ReadVia(s.Secrets, dir); err != nil {
			return out, fmt.Errorf("the saved settings in the database cannot be read, so nothing was written: %w", err)
		}
	} else {
		var held bool
		if err := s.Secrets.Pool.QueryRow(ctx, `select exists(select 1 from state_secret where body <> '')
			or exists(select 1 from state_file where folder = any($1) and not deleted)`, names).Scan(&held); err != nil {
			return out, err
		}
		if held {
			return out, ErrNotEmpty
		}
	}
	raw, err := secrets.FileBackend{}.Load(dir)
	if err != nil {
		return out, err
	}
	var local secrets.Store
	if raw != nil {
		if local, err = secrets.ReadVia(secrets.FileBackend{}, dir); err != nil {
			return out, err
		}
		for _, section := range local {
			out.Sections++
			out.Values += len(section)
		}
	}
	if replace && len(local) == 0 && !opts.EmptySettings {
		return out, ErrNoLocalSettings
	}
	if replace {
		works := opts.SignInWorks
		if works == nil {
			works = func(s secrets.Store) bool { return s[signInSection][signInKey] != "" }
		}
		from, to := "", ""
		if works(shared) {
			from = shared[signInSection][signInKey]
		}
		if works(local) {
			to = local[signInSection][signInKey]
		}
		if from != "" && to == "" && !opts.SignInOff {
			return out, ErrSignInOff
		}
		if opts.Report != nil {
			for _, line := range replacePlan(shared, local, from, to) {
				opts.Report(line)
			}
		}
	}
	if raw != nil {
		if local, err = secrets.Set(local, signInSection, signInChangedKey, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return out, err
		}
		if raw, err = secrets.Render(local, dir, raw); err != nil {
			return out, err
		}
	}
	files := map[string][]change{}
	for _, f := range s.Folders.List {
		list, err := localFiles(f)
		if err != nil {
			return out, fmt.Errorf("read the folder %s: %w", f.Name, err)
		}
		var moved Moved
		for _, c := range list {
			if err := s.Folders.upload(ctx, filepath.Join(f.Root, filepath.FromSlash(c.rel)), c.m.sum); err != nil {
				return out, fmt.Errorf("%s: %w", c.rel, err)
			}
			moved.Files++
			moved.Bytes += c.m.size
		}
		files[f.Name] = list
		out.Folders[f.Name] = moved
	}
	err = pgx.BeginFunc(ctx, s.Secrets.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock_shared(hashtextextended($1, 0))`, cleanLockKey); err != nil {
			return err
		}
		if raw != nil || replace {
			if err := updateTx(ctx, tx, dir, func([]byte) ([]byte, error) { return bytes.Clone(raw), nil }); err != nil {
				return err
			}
			if raw == nil {
				if _, err := tx.Exec(ctx, `update state_secret set body = '', version = version + 1, updated_at = now() where name = $1`, secretsName); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(ctx, `update state_file set deleted = true, sha256 = '', size = 0, seq = nextval('state_file_seq'), updated_at = now()
			where folder = any($1) and not deleted`, names); err != nil {
			return err
		}
		for name, list := range files {
			for _, c := range list {
				if _, err := s.Folders.Store.Stat(ctx, blobKey(c.m.sum)); err != nil {
					return fmt.Errorf("%s: the bucket lost the content before the copy ended: %w", c.rel, err)
				}
				if _, err := tx.Exec(ctx, `insert into state_file (folder, path, sha256, size, mode, deleted, seq)
					values ($1, $2, $3, $4, $5, false, nextval('state_file_seq'))
					on conflict (folder, path) do update set sha256 = excluded.sha256, size = excluded.size, mode = excluded.mode,
						deleted = false, seq = excluded.seq, updated_at = now()`, name, c.rel, c.m.sum, c.m.size, c.mode); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	return out, s.verifyCopy(ctx, dir, local, files)
}

func (s *Shared) verifyCopy(ctx context.Context, dir string, local secrets.Store, files map[string][]change) error {
	stored, err := secrets.ReadVia(s.Secrets, dir)
	if err != nil {
		return fmt.Errorf("the copied settings cannot be read back: %w", err)
	}
	if !maps.EqualFunc(stored, local, maps.Equal) && (len(stored) != 0 || len(local) != 0) {
		return errors.New("the copied settings read back differ from the settings of this install")
	}
	for name, list := range files {
		rows, err := s.Secrets.Pool.Query(ctx, `select path, sha256 from state_file where folder = $1 and not deleted`, name)
		if err != nil {
			return err
		}
		got := map[string]string{}
		var rel, sum string
		if _, err := pgx.ForEachRow(rows, []any{&rel, &sum}, func() error { got[rel] = sum; return nil }); err != nil {
			return err
		}
		want := map[string]string{}
		for _, c := range list {
			want[c.rel] = c.m.sum
		}
		if !maps.Equal(got, want) {
			return fmt.Errorf("the copied file list of the folder %s read back differs from this install", name)
		}
	}
	return nil
}

func localFiles(fo Folder) ([]change, error) {
	var list []change
	err := filepath.WalkDir(fo.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), tempPrefix) {
			return nil
		}
		rel, err := filepath.Rel(fo.Root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if fo.Skip != nil && fo.Skip(rel) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		sum, err := fileSum(p)
		if err != nil {
			return err
		}
		list = append(list, change{rel: rel, m: mark{size: info.Size(), mod: info.ModTime(), sum: sum}, mode: int32(info.Mode().Perm())})
		return nil
	})
	return list, err
}

func settingCount(store secrets.Store) int {
	n := 0
	for _, section := range store {
		n += len(section)
	}
	return n
}

func replacePlan(shared, local secrets.Store, from, to string) []string {
	plan := []string{fmt.Sprintf("The %d saved setting(s) of the shared install go away. The %d saved setting(s) of this install take their place.", settingCount(shared), settingCount(local))}
	switch {
	case from == to && from == "":
		plan = append(plan, "Sign-in stays off.")
	case from == to:
		plan = append(plan, "Sign-in stays on with "+from+".")
	case to == "":
		plan = append(plan, "Sign-in goes off. Other computers then need the setup key, and anyone on this computer acts as the administrator.")
	case from == "":
		plan = append(plan, "Sign-in goes on with "+to+".")
	default:
		plan = append(plan, "Sign-in changes from "+from+" to "+to+".")
	}
	return append(plan, "The shared files go away. The files of this install take their place.")
}
