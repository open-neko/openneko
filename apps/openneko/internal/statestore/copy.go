package statestore

import (
	"context"
	"errors"

	"github.com/open-neko/neko/apps/openneko/internal/secrets"
)

// ErrNotEmpty stops a copy into shared stores that already hold state.
var ErrNotEmpty = errors.New("the shared stores already hold saved settings or files; add --replace to write over them")

// Copied is what CopyLocal copied.
type Copied struct {
	Sections, Values int
	Folders          map[string]Moved
}

// CopyLocal copies the local secrets.json and the local folders into the
// shared stores. The secrets keep their seal; the shared store then seals
// the whole document again with the same key.
func (s *Shared) CopyLocal(ctx context.Context, dir string, replace bool) (Copied, error) {
	out := Copied{Folders: map[string]Moved{}}
	if !replace {
		names := make([]string, 0, len(s.Folders.List))
		for _, f := range s.Folders.List {
			names = append(names, f.Name)
		}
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
	if raw != nil {
		store, err := secrets.ReadVia(secrets.FileBackend{}, dir)
		if err != nil {
			return out, err
		}
		for _, section := range store {
			out.Sections++
			out.Values += len(section)
		}
		if err := s.Secrets.Update(dir, func([]byte) ([]byte, error) { return raw, nil }); err != nil {
			return out, err
		}
	}
	for _, f := range s.Folders.List {
		one := &Folders{Pool: s.Folders.Pool, Store: s.Folders.Store, List: []Folder{f}}
		moved, err := one.Push(ctx)
		out.Folders[f.Name] = moved
		if err != nil {
			return out, err
		}
	}
	return out, nil
}
