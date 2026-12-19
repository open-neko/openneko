package filestore

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dosco/graphjin/core/v3/fstable"
)

// fakeAzure answers the Blob Storage calls of the client with the shapes of
// recorded service answers. It keeps blobs in memory.
type fakeAzure struct {
	mu      sync.Mutex
	blobs   map[string][]byte
	types   map[string]string
	signed  int
	unsized int
}

const fakeAccount, fakeContainer = "devacct", "box"

var fakeTime = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func (f *fakeAzure) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "SharedKey "+fakeAccount+":") || r.Header.Get("x-ms-date") == "" {
		w.Header().Set("x-ms-error-code", "AuthenticationFailed")
		w.WriteHeader(http.StatusForbidden)
		return
	}
	f.signed++
	rest, ok := strings.CutPrefix(r.URL.Path, "/"+fakeAccount+"/"+fakeContainer)
	if !ok {
		w.Header().Set("x-ms-error-code", "ContainerNotFound")
		w.WriteHeader(http.StatusNotFound)
		return
	}
	q := r.URL.Query()
	w.Header().Set("x-ms-version", "2020-10-02")
	if rest == "" && q.Get("restype") == "container" {
		if q.Get("comp") == "list" {
			f.list(w, q.Get("prefix"), q.Get("marker"), q.Get("maxresults"))
			return
		}
		w.Header().Set("ETag", `"0x1"`)
		w.Header().Set("Last-Modified", fakeTime.Format(http.TimeFormat))
		w.WriteHeader(http.StatusOK)
		return
	}
	name := strings.TrimPrefix(rest, "/")
	body, found := f.blobs[name]
	notFound := func() {
		w.Header().Set("x-ms-error-code", "BlobNotFound")
		w.WriteHeader(http.StatusNotFound)
	}
	switch r.Method {
	case http.MethodPut:
		if r.Header.Get("x-ms-blob-type") != "BlockBlob" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.ContentLength < 0 {
			f.unsized++
		}
		data, _ := io.ReadAll(r.Body)
		f.blobs[name] = data
		f.types[name] = r.Header.Get("x-ms-blob-content-type")
		w.Header().Set("ETag", `"0x2"`)
		w.Header().Set("Last-Modified", fakeTime.Format(http.TimeFormat))
		w.WriteHeader(http.StatusCreated)
	case http.MethodHead, http.MethodGet:
		if !found {
			notFound()
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("Content-Type", f.types[name])
		w.Header().Set("ETag", `"0x2"`)
		w.Header().Set("Last-Modified", fakeTime.Format(http.TimeFormat))
		w.Header().Set("x-ms-blob-type", "BlockBlob")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	case http.MethodDelete:
		if !found {
			notFound()
			return
		}
		delete(f.blobs, name)
		w.WriteHeader(http.StatusAccepted)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

type fakeBlobList struct {
	XMLName    xml.Name       `xml:"EnumerationResults"`
	Prefix     string         `xml:"Prefix"`
	Blobs      []fakeBlobItem `xml:"Blobs>Blob"`
	NextMarker string         `xml:"NextMarker"`
}

type fakeBlobItem struct {
	Name       string `xml:"Name"`
	Properties struct {
		LastModified  string `xml:"Last-Modified"`
		Etag          string `xml:"Etag"`
		ContentLength int    `xml:"Content-Length"`
		ContentType   string `xml:"Content-Type"`
		BlobType      string `xml:"BlobType"`
	} `xml:"Properties"`
}

func (f *fakeAzure) list(w http.ResponseWriter, prefix, marker, max string) {
	var names []string
	for name := range f.blobs {
		if strings.HasPrefix(name, prefix) && name >= marker {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	size, _ := strconv.Atoi(max)
	if size <= 0 || size > 2 {
		size = 2
	}
	out := fakeBlobList{Prefix: prefix}
	if len(names) > size {
		out.NextMarker = names[size]
		names = names[:size]
	}
	for _, name := range names {
		var item fakeBlobItem
		item.Name = name
		item.Properties.LastModified = fakeTime.Format(http.TimeFormat)
		item.Properties.Etag = "0x2"
		item.Properties.ContentLength = len(f.blobs[name])
		item.Properties.ContentType = f.types[name]
		item.Properties.BlobType = "BlockBlob"
		out.Blobs = append(out.Blobs, item)
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, xml.Header)
	_ = xml.NewEncoder(w).Encode(out)
}

func openFakeAzure(t *testing.T) (Store, *fakeAzure) {
	t.Helper()
	fake := &fakeAzure{blobs: map[string][]byte{}, types: map[string]string{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	store, err := Open(context.Background(), Config{Dir: t.TempDir(), Bucket: "az://" + fakeContainer + "/state", Endpoint: srv.URL + "/" + fakeAccount,
		AccessKeyID: fakeAccount, SecretKey: "ZmFrZS1hY2NvdW50LWtleQ=="})
	if err != nil {
		t.Fatal(err)
	}
	return store, fake
}

func TestAzureStoreKeepsFilesUnderItsPrefix(t *testing.T) {
	ctx := context.Background()
	store, fake := openFakeAzure(t)
	if store.Name() != "azure" || !strings.Contains(store.Describe(), "az://box/state/") {
		t.Fatalf("store %s: %s", store.Name(), store.Describe())
	}
	if err := store.Check(ctx); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"blobs/aa/one", "blobs/bb/two", "blobs/cc/three"} {
		e, err := store.Put(ctx, key, strings.NewReader("body of "+key), fstable.PutMeta{})
		if err != nil || e.Size != int64(len("body of "+key)) {
			t.Fatalf("put %s: %+v %v", key, e, err)
		}
	}
	if _, ok := fake.blobs["state/blobs/aa/one"]; !ok || fake.unsized != 0 {
		t.Fatalf("the blob is not under the prefix, or was sent with no length: %v", fake.blobs)
	}
	e, err := store.Stat(ctx, "blobs/bb/two")
	if err != nil || e.Size != int64(len("body of blobs/bb/two")) || !e.ModifiedAt.Equal(fakeTime) {
		t.Fatalf("stat: %+v %v", e, err)
	}
	body, _, err := store.Get(ctx, "blobs/cc/three")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(body)
	body.Close()
	if string(got) != "body of blobs/cc/three" {
		t.Fatalf("get: %q", got)
	}
	var keys []string
	after := ""
	for {
		entries, next, err := store.List(ctx, fstable.ListOpts{Prefix: "blobs/", After: after})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			keys = append(keys, e.Key)
		}
		if next == "" {
			break
		}
		after = next
	}
	if strings.Join(keys, ",") != "blobs/aa/one,blobs/bb/two,blobs/cc/three" {
		t.Fatalf("list over pages: %v", keys)
	}
	if err := store.Delete(ctx, "blobs/aa/one"); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, "blobs/aa/one"); err != nil {
		t.Fatalf("a second delete: %v", err)
	}
	if _, err := store.Stat(ctx, "blobs/aa/one"); !errors.Is(err, fstable.ErrNotFound) {
		t.Fatalf("stat of a removed blob: %v", err)
	}
	if _, _, err := store.Get(ctx, "blobs/aa/one"); !errors.Is(err, fstable.ErrNotFound) {
		t.Fatalf("get of a removed blob: %v", err)
	}
	if _, err := store.Put(ctx, "../escape", strings.NewReader("x"), fstable.PutMeta{}); err == nil {
		t.Fatal("a key with .. was written")
	}
	if fake.signed == 0 {
		t.Fatal("no call carried the shared key signature")
	}
}

func TestAzureStoreRefusesIncompleteSettings(t *testing.T) {
	for _, c := range []Config{
		{Bucket: "az://", Endpoint: "https://a.blob.core.windows.net", AccessKeyID: "a", SecretKey: "a2V5"},
		{Bucket: "az://box", AccessKeyID: "a", SecretKey: "a2V5"},
		{Bucket: "az://box", Endpoint: "https://a.blob.core.windows.net"},
		{Bucket: "az://box", Endpoint: "http://a.blob.core.windows.net", AccessKeyID: "a", SecretKey: "a2V5"},
		{Bucket: "az://box/../x", Endpoint: "https://a.blob.core.windows.net", AccessKeyID: "a", SecretKey: "a2V5"},
	} {
		if _, err := Open(context.Background(), c); err == nil {
			t.Errorf("opened %+v", c)
		}
	}
}
