package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/open-neko/neko/apps/openneko/assets"
	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/db"
	"github.com/open-neko/neko/apps/openneko/internal/files"
	"github.com/open-neko/neko/apps/openneko/internal/secretenv"
	"github.com/open-neko/neko/apps/openneko/internal/testmode"
	"github.com/open-neko/neko/apps/openneko/internal/testpg"
)

func TestServeInitGivesEachServeRoleOnlyItsTables(t *testing.T) {
	url := testpg.URL(t)
	ctx := context.Background()
	base, err := pgx.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "select pg_advisory_lock(7129)"); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("serve_init_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "create database "+name); err != nil {
		t.Fatal(err)
	}
	filesRole, subsRole, storeRole := db.FilesRole(name), db.RetiredSubscriptionsRole(name), db.GraphjinStoreRole(name)
	t.Cleanup(func() {
		admin.Exec(context.Background(), "drop database "+name+" with (force)") //nolint:errcheck
		admin.Exec(context.Background(), "drop role if exists "+filesRole)      //nolint:errcheck
		admin.Exec(context.Background(), "drop role if exists "+subsRole)       //nolint:errcheck
		admin.Exec(context.Background(), "drop role if exists "+storeRole)      //nolint:errcheck
		admin.Close(context.Background())
	})

	conn := db.ConnConfig{Host: base.Host, Port: int(base.Port), User: base.User, Password: base.Password, Database: name, SSLMode: "disable"}
	mig, err := pgx.Connect(ctx, conn.DSN())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&db.Migrator{FS: assets.MigrationsFS, Dir: "migrations"}).Apply(ctx, mig, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := mig.Exec(ctx, `insert into organization (id, name) values (gen_random_uuid(), 'x')`); err != nil {
		t.Fatal(err)
	}
	// An install from a release before 7.0 has the subscriptions role and its login file.
	if _, err := mig.Exec(ctx, "create role "+subsRole+" login password 'old'; grant usage on schema public to "+subsRole+"; grant select on workflow_output to "+subsRole); err != nil {
		t.Fatal(err)
	}
	mig.Close(ctx)

	configDir := t.TempDir()
	out := filepath.Join(t.TempDir(), "credentials")
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, retiredSubsFile), []byte("postgres://old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := writeServeCredentials(ctx, conn, configDir, out); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	var retired bool
	if err := admin.QueryRow(ctx, "select exists (select from pg_roles where rolname = $1)", subsRole).Scan(&retired); err != nil || retired {
		t.Fatalf("the %s role is still there: %v", subsRole, err)
	}
	if _, err := os.Stat(filepath.Join(out, retiredSubsFile)); !os.IsNotExist(err) {
		t.Fatalf("%s is still there: %v", retiredSubsFile, err)
	}
	for _, f := range []string{serveTokenKeyFile, serveDatabaseFile, serveStoreFile, serveStoreKeyFile, serveGraphJinJWT} {
		info, err := os.Stat(filepath.Join(out, f))
		if err != nil {
			t.Fatal(err)
		}
		if !testmode.Is(t, info, 0o640) {
			t.Fatalf("%s mode %v", f, info.Mode().Perm())
		}
	}

	key, dsn, err := serveKeyAndDatabase(out, false)
	if err != nil {
		t.Fatal(err)
	}
	values, err := serveCredentials(ctx, conn, configDir)
	if err != nil {
		t.Fatal(err)
	}
	handed := map[string]string{}
	for file, value := range values {
		handed[serveHandNames[file]] = value
	}
	if len(handed) != 5 {
		t.Fatalf("the hand-over holds %d values, want 5", len(handed))
	}
	secretenv.Hand(handed)
	t.Cleanup(func() {
		for name := range handed {
			secretenv.Hand(map[string]string{name: ""})
		}
	})
	if !serveCredentialsHanded() {
		t.Fatal("serve does not see the handed credentials")
	}
	handedKey, handedDSN, err := serveKeyAndDatabase("", true)
	if err != nil || !bytes.Equal(handedKey, key) || handedDSN != dsn {
		t.Fatalf("the handed credentials differ from the files: %v", err)
	}
	want, err := config.SigningSecret(configDir, files.TokenLabel)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(key, want) {
		t.Fatal("token key does not match the key web and worker sign with")
	}
	session, err := config.SigningSecret(configDir, "session-cookie:v1")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(key, session) {
		t.Fatal("the serve token key is the session cookie secret")
	}
	secret, err := os.ReadFile(filepath.Join(configDir, "secret-key"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{serveTokenKeyFile, serveDatabaseFile, serveStoreFile} {
		raw, _ := os.ReadFile(filepath.Join(out, f))
		if bytes.Contains(raw, bytes.TrimSpace(secret)) {
			t.Fatalf("%s holds the secret-key", f)
		}
		if f == serveTokenKeyFile {
			if string(raw) != hex.EncodeToString(key)+"\n" {
				t.Fatalf("%s holds more than the token key", f)
			}
			continue
		}
		role, err := pgx.ParseConfig(strings.TrimSpace(string(raw)))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if role.User == base.User || role.Password == base.Password || len(role.Password) < 32 {
			t.Fatalf("%s signs in as the main user or with the main database password", f)
		}
	}

	role, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect as %s: %v", filesRole, err)
	}
	defer role.Close(ctx)
	if _, err := role.Exec(ctx, `insert into file_content_file (key, scope, id, base, version) values ('k', 's', 'i', 'b', 'v')`); err != nil {
		t.Fatal(err)
	}
	if _, err := role.Exec(ctx, `insert into file_content_unit (key, location, body) values ('k', 'l', 'hello world')`); err != nil {
		t.Fatal(err)
	}
	if _, err := role.Exec(ctx, `insert into file_content_table (scope, name, key, ord, file, info) values ('s', 't', 'k', 0, 'f', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := role.Exec(ctx, `update file_content_file set text = 't' where key = 'k'`); err != nil {
		t.Fatal(err)
	}
	if _, err := role.Exec(ctx, `delete from file_content_file where key = 'k'`); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`select count(*) from organization`,
		`select count(*) from app_user`,
		`select count(*) from app_device`,
		`select count(*) from user_group`,
		`select count(*) from user_group_membership`,
		`select count(*) from data_source_secret`,
		`select count(*) from llm_provider_config`,
		`select count(*) from workflow_output`,
		`create table serve_owned (id int)`,
		`create role serve_made`,
	} {
		_, err := role.Exec(ctx, sql)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("%s running %q: want permission denied, got %v", filesRole, sql, err)
		}
	}
	sealKey, err := os.ReadFile(filepath.Join(out, serveStoreKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if seal, err := hex.DecodeString(strings.TrimSpace(string(sealKey))); err != nil || len(seal) != 32 || bytes.Equal(seal, key) || bytes.Contains(sealKey, bytes.TrimSpace(secret)) {
		t.Fatalf("%s is not a key of its own", serveStoreKeyFile)
	}
	storeURL, err := os.ReadFile(filepath.Join(out, serveStoreFile))
	if err != nil {
		t.Fatal(err)
	}
	store, err := pgx.Connect(ctx, strings.TrimSpace(string(storeURL)))
	if err != nil {
		t.Fatalf("connect as %s: %v", storeRole, err)
	}
	defer store.Close(ctx)
	for _, sql := range []string{
		`create schema if not exists ` + db.GraphjinStoreSchema,
		`create table if not exists ` + db.GraphjinStoreSchema + `.artifacts (id text primary key)`,
		`insert into ` + db.GraphjinStoreSchema + `.artifacts (id) values ('a')`,
		// GraphJin runs this at each start, when the schema is there.
		`create schema if not exists ` + db.GraphjinStoreSchema,
	} {
		if _, err := store.Exec(ctx, sql); err != nil {
			t.Fatalf("%s running %q: %v", storeRole, sql, err)
		}
	}
	for _, sql := range []string{
		`select count(*) from organization`,
		`select count(*) from data_source_secret`,
		`select count(*) from llm_provider_config`,
		`select count(*) from app_user`,
		`select count(*) from workflow_output`,
		`select count(*) from file_content_unit`,
		`create table store_owned (id int)`,
		`create role store_made`,
	} {
		_, err := store.Exec(ctx, sql)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("%s running %q: want permission denied, got %v", storeRole, sql, err)
		}
	}
}

func TestRoleDatabaseURLKeepsHostAndTLS(t *testing.T) {
	got, err := roleDatabaseURL(db.ConnConfig{
		URL: "postgres://neko:old@db.example.com:6432/meta?sslmode=verify-full&sslrootcert=%2Fetc%2Fca.pem",
	}, db.FilesRolePrefix, "p@ss/word")
	if err != nil {
		t.Fatal(err)
	}
	want := "postgres://neko_files:p%40ss%2Fword@db.example.com:6432/meta?sslmode=verify-full&sslrootcert=%2Fetc%2Fca.pem"
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}

	got, err = roleDatabaseURL(db.ConnConfig{Host: "neko-db", Port: 5432, User: "neko", Password: "x", Database: "neko"}, db.FilesRolePrefix, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if got != "postgres://neko_files:pw@neko-db:5432/neko?sslmode=disable" {
		t.Fatalf("fields: got %s", got)
	}

	if _, err := roleDatabaseURL(db.ConnConfig{URL: "mysql://x@y/z"}, db.FilesRolePrefix, "pw"); err == nil {
		t.Fatal("a non-postgres URL must fail")
	}
}

func TestSeedGraphjinConfigCreatesOnceAndDropsTheShellSupervisor(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "graphjin")
	seed := filepath.Join(t.TempDir(), "seed.yml")
	if err := os.WriteFile(seed, []byte("secrets:\n  keystore:\n    key: \"REPLACE_WITH_BASE64_32_BYTE_KEY\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "agentic.yml")
	created, err := seedGraphjinConfig(file, seed)
	if err != nil || !created {
		t.Fatalf("first seed: created=%v err=%v", created, err)
	}
	first, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(first, []byte(graphjinKeystorePlaceholder)) {
		t.Fatalf("the keystore placeholder is still in the config:\n%s", first)
	}
	if info, _ := os.Stat(file); !testmode.Is(t, info, 0o640) {
		t.Fatalf("config mode %v", info.Mode().Perm())
	}

	stale := filepath.Join(dir, ".openneko-graphjin-supervisor.sh")
	if err := os.WriteFile(stale, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	created, err = seedGraphjinConfig(file, seed)
	if err != nil || created {
		t.Fatalf("second seed: created=%v err=%v", created, err)
	}
	again, _ := os.ReadFile(file)
	if !bytes.Equal(first, again) {
		t.Fatal("an existing config was replaced")
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the shell supervisor copy is still there: %v", err)
	}

	if _, err := seedGraphjinConfig(filepath.Join(t.TempDir(), "agentic.yml"), ""); err == nil {
		t.Fatal("a missing config with no seed must fail")
	}
}
