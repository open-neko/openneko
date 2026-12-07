package webfront

import (
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore/gjstoretest"
)

// storeDocument gives a a GraphJin store that holds doc. The store takes a
// part of a configuration; "" leaves it empty.
func storeDocument(t *testing.T, a *API, doc string) *gjstore.Store {
	t.Helper()
	s := gjstoretest.Unchecked(t, doc)
	a.GJ = s
	return s
}
