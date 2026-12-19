package filestore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blockblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"
	"github.com/dosco/graphjin/core/v3/fstable"
)

const azurePrefix = "az://"

// azureStore is a container of Azure Blob Storage. The bucket setting is
// az://container[/prefix], the endpoint is the account address, the key id is
// the account name and the secret is the account key.
type azureStore struct {
	client *container.Client
	prefix string
	where  string
	spool  string
}

func parseAzure(raw string) (name, prefix string, err error) {
	rest, _ := strings.CutPrefix(raw, azurePrefix)
	name, prefix, _ = strings.Cut(rest, "/")
	if name == "" {
		return "", "", errors.New("the bucket setting az://container names no container")
	}
	prefix = strings.Trim(prefix, "/")
	for _, seg := range strings.Split(prefix, "/") {
		if seg == "." || seg == ".." {
			return "", "", fmt.Errorf("the bucket prefix %q holds a . or .. part", prefix)
		}
	}
	if prefix != "" {
		prefix += "/"
	}
	return name, prefix, nil
}

func openAzure(c Config) (Store, error) {
	name, prefix, err := parseAzure(c.Bucket)
	if err != nil {
		return nil, err
	}
	endpoint, err := parseEndpoint(c.Endpoint)
	if err != nil {
		return nil, err
	}
	if endpoint == "" {
		return nil, errors.New("an az:// bucket needs the endpoint of the storage account, for example https://account.blob.core.windows.net")
	}
	if c.AccessKeyID == "" || c.SecretKey == "" {
		return nil, errors.New("an az:// bucket needs the account name as the key id and the account key as the secret")
	}
	cred, err := container.NewSharedKeyCredential(c.AccessKeyID, c.SecretKey)
	if err != nil {
		return nil, fmt.Errorf("the account key of the az:// bucket: %w", err)
	}
	client, err := container.NewClientWithSharedKeyCredential(endpoint+"/"+name, cred, &container.ClientOptions{ClientOptions: azcore.ClientOptions{
		Retry: policy.RetryOptions{MaxRetries: 3, TryTimeout: 5 * time.Minute},
	}})
	if err != nil {
		return nil, err
	}
	spool := c.Dir
	if spool == "" {
		spool = os.TempDir()
	}
	return &azureStore{client: client, prefix: prefix, where: "container " + azurePrefix + name + "/" + prefix + " at " + endpoint, spool: spool}, nil
}

func (a *azureStore) Name() string     { return "azure" }
func (a *azureStore) Describe() string { return a.where }

func (a *azureStore) Check(ctx context.Context) error {
	if _, err := a.client.GetProperties(ctx, nil); err != nil {
		return fmt.Errorf("reach %s: %w", a.where, azurePlain(err))
	}
	return nil
}

func (a *azureStore) object(key string) (string, error) {
	key = strings.TrimPrefix(key, "/")
	if key == "" {
		return "", errors.New("empty key")
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("unsafe key %q", key)
		}
	}
	return a.prefix + key, nil
}

func (a *azureStore) entry(key string, size *int64, etag *azcore.ETag, ctype *string, mod *time.Time) fstable.Entry {
	e := fstable.Entry{Key: key}
	if size != nil {
		e.Size = *size
	}
	if etag != nil {
		e.ETag = string(*etag)
	}
	if ctype != nil {
		e.ContentType = *ctype
	}
	if mod != nil {
		e.ModifiedAt = *mod
	}
	return e
}

func (a *azureStore) List(ctx context.Context, opts fstable.ListOpts) ([]fstable.Entry, string, error) {
	limit := int32(opts.Limit)
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	prefix := a.prefix + strings.TrimPrefix(opts.Prefix, "/")
	o := &container.ListBlobsFlatOptions{Prefix: &prefix, MaxResults: &limit}
	if opts.After != "" {
		o.Marker = &opts.After
	}
	page, err := a.client.NewListBlobsFlatPager(o).NextPage(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("list %s: %w", a.where, azurePlain(err))
	}
	var entries []fstable.Entry
	if page.Segment != nil {
		for _, item := range page.Segment.BlobItems {
			if item == nil || item.Name == nil {
				continue
			}
			key, ok := strings.CutPrefix(*item.Name, a.prefix)
			if !ok || key == "" || strings.HasSuffix(key, "/") {
				continue
			}
			var size *int64
			var etag *azcore.ETag
			var ctype *string
			var mod *time.Time
			if p := item.Properties; p != nil {
				size, etag, ctype, mod = p.ContentLength, p.ETag, p.ContentType, p.LastModified
			}
			entries = append(entries, a.entry(key, size, etag, ctype, mod))
		}
	}
	next := ""
	if page.NextMarker != nil {
		next = *page.NextMarker
	}
	return entries, next, nil
}

func (a *azureStore) Stat(ctx context.Context, key string) (fstable.Entry, error) {
	obj, err := a.object(key)
	if err != nil {
		return fstable.Entry{}, err
	}
	p, err := a.client.NewBlobClient(obj).GetProperties(ctx, nil)
	if err != nil {
		if azureNotFound(err) {
			return fstable.Entry{}, fstable.ErrNotFound
		}
		return fstable.Entry{}, fmt.Errorf("stat %s: %w", key, azurePlain(err))
	}
	return a.entry(key, p.ContentLength, p.ETag, p.ContentType, p.LastModified), nil
}

func (a *azureStore) Get(ctx context.Context, key string) (io.ReadCloser, fstable.Entry, error) {
	obj, err := a.object(key)
	if err != nil {
		return nil, fstable.Entry{}, err
	}
	res, err := a.client.NewBlobClient(obj).DownloadStream(ctx, nil)
	if err != nil {
		if azureNotFound(err) {
			return nil, fstable.Entry{}, fstable.ErrNotFound
		}
		return nil, fstable.Entry{}, fmt.Errorf("get %s: %w", key, azurePlain(err))
	}
	return res.Body, a.entry(key, res.ContentLength, res.ETag, res.ContentType, res.LastModified), nil
}

// Put spools the body to a file first: a single upload needs to know its
// length and to read the body again on a retry.
func (a *azureStore) Put(ctx context.Context, key string, body io.Reader, meta fstable.PutMeta) (fstable.Entry, error) {
	obj, err := a.object(key)
	if err != nil {
		return fstable.Entry{}, err
	}
	tmp, err := os.CreateTemp(a.spool, ".openneko-upload-*")
	if err != nil {
		return fstable.Entry{}, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	size, err := io.Copy(tmp, body)
	if err != nil {
		return fstable.Entry{}, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return fstable.Entry{}, err
	}
	ctype := meta.ContentType
	if ctype == "" {
		ctype = guessType(key)
	}
	res, err := a.client.NewBlockBlobClient(obj).Upload(ctx, tmp, &blockblob.UploadOptions{HTTPHeaders: &blob.HTTPHeaders{BlobContentType: &ctype}})
	if err != nil {
		return fstable.Entry{}, fmt.Errorf("put %s: %w", key, azurePlain(err))
	}
	return a.entry(key, &size, res.ETag, &ctype, res.LastModified), nil
}

func (a *azureStore) Delete(ctx context.Context, key string) error {
	obj, err := a.object(key)
	if err != nil {
		return err
	}
	if _, err := a.client.NewBlobClient(obj).Delete(ctx, nil); err != nil && !azureNotFound(err) {
		return fmt.Errorf("delete %s: %w", key, azurePlain(err))
	}
	return nil
}

func (a *azureStore) Presign(context.Context, string, fstable.PresignOp, time.Duration) (string, error) {
	return "", fstable.ErrUnsupported
}

func azureNotFound(err error) bool {
	var re *azcore.ResponseError
	return errors.As(err, &re) && (re.StatusCode == 404 || re.ErrorCode == "BlobNotFound")
}

// azurePlain keeps the service's status and error code and drops the SDK's
// request dump.
func azurePlain(err error) error {
	var re *azcore.ResponseError
	if errors.As(err, &re) {
		if re.ErrorCode != "" {
			return fmt.Errorf("%d %s", re.StatusCode, re.ErrorCode)
		}
		return fmt.Errorf("status %d", re.StatusCode)
	}
	return err
}
