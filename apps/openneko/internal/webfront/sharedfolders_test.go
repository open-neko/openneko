package webfront

import (
	"context"
	"testing"
)

type countedFolders struct{ pulls, kicks int }

func (c *countedFolders) Pull(context.Context) error         { c.pulls++; return nil }
func (c *countedFolders) Kick()                              { c.kicks++ }
func (c *countedFolders) Clean(context.Context) (int, error) { return 0, nil }

func TestSharedFoldersAreUsedOnlyWhenSet(t *testing.T) {
	laptop := &API{}
	laptop.pullSharedFolders(context.Background())
	laptop.kickSharedFolders()
	shared := &countedFolders{}
	a := &API{Shared: shared}
	a.pullSharedFolders(context.Background())
	a.kickSharedFolders()
	if shared.pulls != 1 || shared.kicks != 1 {
		t.Fatalf("pulls=%d kicks=%d", shared.pulls, shared.kicks)
	}
}
