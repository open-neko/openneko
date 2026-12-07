package webfront

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/open-neko/neko/apps/openneko/internal/gjhost"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
)

var errNoGraphjinStore = errors.New("this OpenNeko has no GraphJin store; `openneko serve-init` creates it")

// graphjinStore is the store of the customer GraphJin configuration.
func (a *API) graphjinStore(ctx context.Context) (*gjstore.Store, error) {
	a.gjMu.Lock()
	defer a.gjMu.Unlock()
	if a.GJ != nil {
		return a.GJ, nil
	}
	if a.OpenGraphJinStore == nil {
		return nil, errNoGraphjinStore
	}
	store, err := a.OpenGraphJinStore(ctx)
	if err != nil {
		return nil, err
	}
	a.GJ = store
	return store, nil
}

// graphjinDocument is the stored configuration. It is nil when the store
// holds no document.
func (a *API) graphjinDocument(ctx context.Context) ([]byte, error) {
	store, err := a.graphjinStore(ctx)
	if err != nil {
		return nil, err
	}
	doc, version, err := store.Read(ctx)
	if err != nil || version == gjhost.NoStoredConfig {
		return nil, err
	}
	return doc, nil
}

// graphjinFolder is GraphJin's folder: OpenAPI files, saved queries and the
// staged file sources. It is "" when OpenNeko runs no GraphJin.
func graphjinFolder() string {
	file := strings.TrimSpace(os.Getenv("OPENNEKO_GRAPHJIN_CONFIG"))
	if file == "" {
		return ""
	}
	return filepath.Dir(file)
}

// changeGraphjin makes one change of the stored configuration.
func (a *API) changeGraphjin(ctx context.Context, change gjstore.Change) (gjstore.Applied, error) {
	store, err := a.graphjinStore(ctx)
	if err != nil {
		return gjstore.Applied{}, err
	}
	return store.Apply(ctx, change)
}

// restoreGraphjin puts before back when the document is still after.
func (a *API) restoreGraphjin(ctx context.Context, actor, reason string, applied gjstore.Applied) error {
	if !applied.Changed {
		return nil
	}
	_, err := a.changeGraphjin(ctx, gjstore.Change{Actor: actor, Reason: reason, Edit: func(doc []byte) ([]byte, error) {
		if string(doc) != string(applied.After) {
			return nil, errors.New("the GraphJin configuration changed after this change; the newer state is kept")
		}
		return applied.Before, nil
	}})
	return err
}
