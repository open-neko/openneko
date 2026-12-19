package webfront

import (
	"context"
	"log"
	"time"
)

// SharedFolders keeps the agent folder of this copy of web in step with the
// other copies: Pull gets their changes, Kick sends this copy's changes soon,
// and Clean removes old content that no file names from the bucket.
type SharedFolders interface {
	Pull(ctx context.Context) error
	Kick()
	Clean(ctx context.Context) (int, error)
}

const sharedPullWait = 10 * time.Second

// pullSharedFolders gets the changes of the other copies before a turn reads
// the agent folder. A laptop has no shared folders.
func (a *API) pullSharedFolders(ctx context.Context) {
	if a.Shared == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, sharedPullWait)
	defer cancel()
	if err := a.Shared.Pull(ctx); err != nil {
		log.Printf("[shared-folders] the turn starts without the latest changes of the other copies: %v", err)
	}
}

func (a *API) kickSharedFolders() {
	if a.Shared != nil {
		a.Shared.Kick()
	}
}
