package webfront

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"

	"github.com/open-neko/neko/apps/openneko/internal/gjconfig"
	"github.com/open-neko/neko/apps/openneko/internal/gjstore"
)

type openAPIActionAsset struct {
	id             string
	content        string
	checksumSha256 string
	title          string
	version        *string
	baseURL        string
}

var apiKeyNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

var apiAuthSchemes = []string{"none", "bearer", "basic", "api_key"}

// apiSecretDatabase is the database part of a saved secret for an API. A
// saved secret names a host, a port, a database and a login; an API has no
// database, so its secrets all carry this word.
const apiSecretDatabase = "api"

// apiAuthConfig is DeepORG's auth block for an API source. The secret
// comes from the saved secrets and goes only to the host of baseURL.
func (a *API) apiAuthConfig(ctx context.Context, orgID, baseURL string, payload *jsObj, got func(string)) (*jsObj, error) {
	scheme := selectedText(payload.vals["authScheme"], "none")
	if scheme == "none" {
		if jsTruthy(payload.vals["replace"]) {
			return jsObjOf("scheme", "", "token", "", "username", "", "password", "", "key_name", "", "key_value", "", "key_in", ""), nil
		}
		return nil, nil
	}
	ref := trimmedText(payload.vals["secretRef"])
	if ref == "" {
		return nil, errors.New("the API sign-in needs a saved secret")
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" {
		return nil, errors.New("the API has no base URL, so OpenNeko cannot tell where the secret goes")
	}
	port := 443.0
	if u.Scheme == "http" {
		port = 80
	}
	if p := u.Port(); p != "" {
		n, _ := strconv.Atoi(p)
		port = float64(n)
	}
	login, keyName, keyIn := "token", trimmedText(payload.vals["keyName"]), selectedText(payload.vals["keyIn"], "header")
	switch scheme {
	case "basic":
		if login = trimmedText(payload.vals["user"]); login == "" {
			return nil, errors.New("basic sign-in needs a user name")
		}
	case "api_key":
		if login = keyName; login == "" {
			return nil, errors.New("an API key needs the name of its header or query parameter")
		}
	}
	secret, err := a.storedSourcePassword(ctx, orgID, ref, apiSecretDatabase, u.Hostname(), &port, apiSecretDatabase, login)
	if err != nil {
		return nil, err
	}
	got(secret)
	auth := jsObjOf("scheme", scheme)
	if jsTruthy(payload.vals["replace"]) {
		// A replace clears the fields of the sign-in that the source had.
		auth = jsObjOf("scheme", scheme, "token", "", "username", "", "password", "", "key_name", "", "key_value", "", "key_in", "")
	}
	switch scheme {
	case "bearer":
		auth.set("token", secret)
	case "basic":
		auth.set("username", login)
		auth.set("password", secret)
	case "api_key":
		auth.set("key_name", keyName)
		auth.set("key_value", secret)
		auth.set("key_in", keyIn)
	}
	return auth, nil
}

func scrubSourcePasswords(message string, passwords []string) string {
	out := message
	for _, secret := range passwords {
		if secret != "" {
			out = strings.ReplaceAll(out, secret, redactedValue)
		}
	}
	return out
}

// applySourceConfigChange makes one change of the sources, roles or table
// access of the customer DeepORG for an admin. payload has the shape of
// sourceConfigChangeShape. No error text holds a password.
func (a *API) applySourceConfigChange(ctx context.Context, orgID, userID string, payload *jsObj) (*jsObj, error) {
	var passwords []string
	res, err := a.runSourceConfigChange(ctx, orgID, userID, payload, &passwords, true)
	if err != nil {
		return nil, errors.New(scrubSourcePasswords(err.Error(), passwords))
	}
	return res, nil
}

func documentSection(doc []byte, key string) any {
	var plain any
	if yaml.Unmarshal(doc, &plain) != nil {
		return nil
	}
	root, _ := jsValueOf(plain).(*jsObj)
	if root == nil {
		return nil
	}
	return root.vals[key]
}

// runSourceConfigChange checks a new API or file source in the running
// DeepORG when live is true. With live false, DeepORG does not run yet and
// loads the new version at its start.
func (a *API) runSourceConfigChange(ctx context.Context, orgID, userID string, payload *jsObj, passwords *[]string, live bool) (*jsObj, error) {
	if payload == nil {
		payload = &jsObj{vals: map[string]any{}}
	}
	action, _ := payload.vals["action"].(string)
	if action == "" {
		return nil, errors.New("the change needs an action")
	}
	store, err := a.graphjinStore(ctx)
	if err != nil {
		return nil, err
	}
	selectedKind, _ := firstOf(payload.vals["kind"]).(string)
	selectedBackend, _ := firstOf(payload.vals["backend"]).(string)
	isManagedOpenAPI := action == "register_source" && selectedKind == "api"
	isManagedLocalFile := action == "register_source" && selectedKind == "file" && selectedBackend == "local"
	sourceName := strings.TrimSpace(jsStr(payload.vals["name"]))

	var specAsset *openAPIActionAsset
	var managedRuntimeDir, managedLocalFile string
	if isManagedOpenAPI {
		specAssetID, _ := payload.vals["specAssetId"].(string)
		if specAssetID == "" {
			return nil, errors.New("the API source has no OpenAPI document")
		}
		var asset openAPIActionAsset
		err := a.DB.QueryRow(ctx, `
			select id::text, content, checksum_sha256, title, version, base_url
			  from openapi_spec_asset
			 where org_id = $1 and id = $2::uuid
			 limit 1`, orgID, specAssetID).Scan(&asset.id, &asset.content, &asset.checksumSha256, &asset.title, &asset.version, &asset.baseURL)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errors.New("the OpenAPI document is not available")
		}
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256([]byte(asset.content))
		if hex.EncodeToString(sum[:]) != asset.checksumSha256 {
			return nil, errors.New("the OpenAPI document failed its integrity check")
		}
		specAsset = &asset
		managedRuntimeDir = gjconfig.RuntimeSpecsDir()
		specFilename, err := managedOpenAPISpecFilename(orgID, sourceName)
		if err != nil {
			return nil, err
		}
		managedLocalFile = filepath.Join(store.Dir, "specs", specFilename)
	}

	var localFileManifest *jsObj
	var managedLocalFilesRoot string
	var managedFileSrc managedSource
	if isManagedLocalFile {
		manifest, err := parseManagedFileSourceManifest(payload.vals["localFiles"], sourceName)
		if err != nil {
			return nil, err
		}
		localFileManifest = manifest
		managedLocalFilesRoot, err = managedFileSourceRuntimeRoot(orgID, sourceName, gjconfig.RuntimeFilesDir())
		if err != nil {
			return nil, err
		}
		managedFileSrc = newManagedSource(filepath.Join(store.Dir, "agentic.yml"), orgID, sourceName)
		dirName, err := managedFileSrc.dirName()
		if err != nil {
			return nil, err
		}
		if dirName != filepath.Base(managedLocalFilesRoot) {
			return nil, errors.New("the storage paths of the file source do not agree")
		}
	}

	options := configUpdateOptions{managedOpenAPISpecsDir: managedRuntimeDir, managedLocalFilesRoot: managedLocalFilesRoot}
	if specAsset != nil {
		options.apiSpec = strings.TrimSuffix(filepath.Base(managedLocalFile), ".yaml")
		auth, err := a.apiAuthConfig(ctx, orgID, specAsset.baseURL, payload, func(secret string) { *passwords = append(*passwords, secret) })
		if err != nil {
			return nil, err
		}
		options.apiAuth = auth
	}
	var secretName string
	update, err := buildGraphjinConfigUpdate(payload, a.sourcePasswordResolver(ctx, orgID, payload, func(ref, password string) {
		if ref == trimmedText(payload.vals["secretRef"]) {
			secretName = ref
		}
		if password != "" {
			*passwords = append(*passwords, password)
		}
	}), options)
	if err != nil {
		return nil, err
	}

	if localFileManifest != nil {
		release, err := managedFileSrc.lock()
		if err != nil {
			return nil, err
		}
		defer release()
		if err := managedFileSrc.assertMutable(); err != nil {
			return nil, err
		}
		if err := managedFileSrc.verifyManifest(localFileManifest); err != nil {
			return nil, err
		}
	}
	restoreSpec := func() error { return nil }
	if specAsset != nil {
		if restoreSpec, err = writeManagedSpec(managedLocalFile, specAsset.content); err != nil {
			return nil, err
		}
	}

	var summary *jsObj
	applied, err := store.Apply(ctx, gjstore.Change{Actor: userID, Reason: sourceChangeReason(action, payload), Reload: specAsset != nil || localFileManifest != nil,
		Edit: func(doc []byte) ([]byte, error) {
			sources := documentSection(doc, "sources")
			if err := assertDatabaseSourcesStayReadOnly(update, sources); err != nil {
				return nil, err
			}
			if action == "register_source" && selectedKind == "file" && !slices.ContainsFunc(configObjects(sources), func(item any) bool {
				o, _ := item.(*jsObj)
				return o != nil && (textOf(o.vals["kind"]) == "database" || textOf(o.vals["kind"]) == "")
			}) {
				return nil, errors.New("DeepORG shows the files as a table of a database source. Add a database source first, then the files")
			}
			if action == "register_source" && !jsTruthy(payload.vals["replace"]) {
				for _, item := range configObjects(sources) {
					if o, ok := item.(*jsObj); ok && strings.EqualFold(jsStr(o.vals["name"]), sourceName) {
						return nil, fmt.Errorf("a source named %q already exists", sourceName)
					}
				}
			}
			var err error
			if summary, err = describeGraphjinConfigChange(sources, documentSection(doc, "roles"), update); err != nil {
				return nil, err
			}
			merged, err := mergeGraphjinConfigUpdate(doc, update)
			if err != nil {
				return nil, err
			}
			text, err := encodeYAML(merged)
			return []byte(text), err
		}})
	// A file source that did not get into the config keeps no upload, so
	// the admin can upload again under the same name.
	dropUploads := func() {
		if localFileManifest == nil {
			return
		}
		if dir, err := managedFileSrc.dirName(); err == nil {
			_ = managedFileSrc.clearLocked(dir)
		}
	}
	if err != nil {
		dropUploads()
		if rbErr := restoreSpec(); rbErr != nil {
			return nil, fmt.Errorf("%w; the OpenAPI file was not put back: %v", err, rbErr)
		}
		return nil, err
	}

	res := jsObjOf("action", action, "changeSummary", summary, "version", applied.Version, "changed", applied.Changed)
	verify := func() error {
		if !live || (specAsset == nil && localFileManifest == nil) {
			return nil
		}
		endpoint, err := a.defaultGraphjinEndpoint(ctx, orgID)
		if err != nil {
			return err
		}
		if endpoint == "" {
			return errors.New("no enabled DeepORG data source")
		}
		token, err := a.mintGraphjinToken(graphjinClaims{orgID: orgID, userID: userID, role: "admin"}, 120*time.Second)
		if err != nil {
			return err
		}
		if specAsset != nil {
			specFile, err := managedOpenAPISpecFilename(orgID, sourceName)
			if err != nil {
				return err
			}
			prefix := strings.TrimSuffix(specFile, ".yaml") + "_"
			found, err := catalogMatches(ctx, endpoint, token,
				`{ and: [{ kind: { in: ["table", "api_operation"] } }, { name: { like: `+strconv.Quote(prefix+"%")+` } }] }`)
			if err != nil {
				return err
			}
			if found == 0 {
				return errors.New("DeepORG loaded the source but shows no operation from its OpenAPI document")
			}
			if err := a.activateOpenAPIAsset(ctx, orgID, sourceName, specAsset.id); err != nil {
				return err
			}
			res.set("openApi", jsObjOf("assetId", specAsset.id, "title", specAsset.title, "version", orNilPtr(specAsset.version),
				"operationCount", float64(found), "checksumSha256", specAsset.checksumSha256))
		}
		if localFileManifest != nil {
			found, err := catalogMatches(ctx, endpoint, token, `{ and: [{ kind: { eq: "table" } }, { name: { eq: `+strconv.Quote(sourceName)+` } }] }`)
			if err != nil {
				return err
			}
			if found == 0 {
				return errors.New("DeepORG loaded the file source but does not show its table")
			}
			if err := managedFileSrc.markApproved(); err != nil {
				return err
			}
			files, _ := localFileManifest.vals["files"].([]any)
			res.set("fileSource", jsObjOf("backend", "local", "fileCount", float64(len(files)),
				"totalSize", localFileManifest.vals["totalSize"], "readOnly", true))
		}
		return nil
	}
	if err := verify(); err != nil {
		dropUploads()
		var failures []string
		if rbErr := restoreSpec(); rbErr != nil {
			failures = append(failures, "the OpenAPI file was not put back: "+rbErr.Error())
		}
		if rbErr := a.restoreGraphjin(context.WithoutCancel(ctx), userID, "put back: "+sourceChangeReason(action, payload), applied); rbErr != nil {
			failures = append(failures, "the old configuration was not put back: "+rbErr.Error())
		}
		if len(failures) > 0 {
			return nil, fmt.Errorf("%w; %s", err, strings.Join(failures, "; "))
		}
		return nil, err
	}
	if secretName != "" {
		res.set("secretRef", secretName)
	}
	return res, nil
}

// activateOpenAPIAsset marks the OpenAPI document of a source as the one
// in use, and the source's earlier document as superseded.
func (a *API) activateOpenAPIAsset(ctx context.Context, orgID, sourceName, assetID string) error {
	return pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			update openapi_spec_asset
			   set status = 'superseded', updated_at = now()
			 where org_id = $1 and source_name = $2 and status = 'active' and id <> $3::uuid`,
			orgID, sourceName, assetID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			update openapi_spec_asset
			   set status = 'active', source_name = $2, activated_at = now(), updated_at = now()
			 where org_id = $1 and id = $3::uuid`,
			orgID, sourceName, assetID)
		return err
	})
}

func sourceChangeReason(action string, payload *jsObj) string {
	name := strings.TrimSpace(jsStr(payload.vals["name"]))
	if name == "" {
		name = strings.TrimSpace(jsStr(payload.vals["source"]))
	}
	if name == "" {
		return strings.ReplaceAll(action, "_", " ")
	}
	return strings.ReplaceAll(action, "_", " ") + ": " + name
}

// writeManagedSpec writes an OpenAPI document into DeepORG's folder. The
// returned function puts the old file back.
func writeManagedSpec(file, content string) (func() error, error) {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return nil, err
	}
	previous, err := os.ReadFile(file)
	had := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	write := func(data []byte, suffix string) error {
		tmp := fmt.Sprintf("%s.%s.%s", file, rand.Text(), suffix)
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return err
		}
		if err := os.Rename(tmp, file); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		return nil
	}
	if err := write([]byte(content), "tmp"); err != nil {
		return nil, err
	}
	return func() error {
		if !had {
			if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		}
		return write(previous, "rollback")
	}, nil
}

// catalogTables counts the catalog tables that match, with retries while
// DeepORG builds its catalog.
// catalogMatches counts the catalog rows that match where. DeepORG fills the
// catalog a moment after a reload, so it asks again for ten seconds.
func catalogMatches(ctx context.Context, endpoint, token, where string) (int, error) {
	for attempt := 0; attempt < 20; attempt++ {
		data, messages, err := gjPost(ctx, endpoint, token, `query { gj_catalog(where: `+where+`, limit: 500) { id } }`)
		if err != nil {
			return 0, err
		}
		if len(messages) > 0 {
			return 0, fmt.Errorf("the catalog check failed: %s", strings.Join(messages, "; "))
		}
		if list, ok := jsGet(data, "gj_catalog").([]any); ok && len(list) > 0 {
			return len(list), nil
		}
		if !sleepCtx(ctx, 500*time.Millisecond) {
			return 0, ctx.Err()
		}
	}
	return 0, nil
}
