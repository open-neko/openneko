package cli

import (
	"archive/tar"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/open-neko/neko/apps/openneko/assets"
	"github.com/open-neko/neko/apps/openneko/internal/compose"
	"github.com/open-neko/neko/apps/openneko/internal/config"
)

func newRestoreCmd() *cobra.Command {
	var confirmation string
	var keyFile string
	var dropForeign bool
	cmd := &cobra.Command{
		Use:   "restore <file> --confirm RESTORE",
		Short: "Restore the database and config volumes from an `openneko backup` file",
		Long: `Decrypt and verify the whole backup file first, then stop the stack, replace
the OpenNeko and DeepORG volumes, restore the database from the dump, and
start the stack again (migrations bring an older backup forward). With an
external database, restore replaces every object that the URL's login owns in
the database that the URL names, and keeps its extensions. It stops before it
changes anything when the login owns objects that OpenNeko did not make;
--drop-foreign-objects drops them too, after you type the database name.
This overwrites live data and configuration.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := validateRestoreArgs(args, confirmation)
			if err != nil {
				return err
			}
			if _, ok := nativeInstall(); ok {
				return runNativeRestore(cmd.Context(), cmd, path, keyFile, dropForeign)
			}
			return runRestore(cmd.Context(), cmd, path, keyFile, dropForeign)
		},
	}
	cmd.Flags().StringVar(&confirmation, "confirm", "", "type RESTORE to allow destructive overwrite")
	cmd.Flags().StringVar(&keyFile, "key-file", "", "Backup key to decrypt with (default: this installation's key)")
	cmd.Flags().BoolVar(&dropForeign, "drop-foreign-objects", false, "With a database URL, also drop the objects that the login owns and OpenNeko did not make")
	return cmd
}

func validateRestoreArgs(args []string, confirmation string) (string, error) {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return "", fmt.Errorf("restore takes exactly one backup file: openneko restore <file> --confirm RESTORE")
	}
	if err := validateRestoreConfirmation(confirmation); err != nil {
		return "", err
	}
	return filepath.Abs(args[0])
}

func validateRestoreConfirmation(raw string) error {
	if raw != "RESTORE" {
		return fmt.Errorf("restore overwrites live data and configuration; pass --confirm RESTORE exactly")
	}
	return nil
}

// verifiedBackup is what a full verification pass learned about a file.
type verifiedBackup struct {
	Manifest backupManifest
}

// verifyBackupFile decrypts and checks the whole file without touching the
// stack: every chunk must authenticate, entries must appear in the order
// backup writes them, each volume must be a readable tar archive and the
// dump must be a pg_dump custom-format archive.
func verifyBackupFile(path, key string) (*verifiedBackup, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	plain, err := newBackupDecrypter(file, key)
	if err != nil {
		return nil, err
	}
	bundle := newBackupBundleReader(plain)
	var result verifiedBackup
	expected := []string{backupManifestEntry}
	index := 0
	for {
		name, entry, err := bundle.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if index >= len(expected) || name != expected[index] {
			return nil, fmt.Errorf("unexpected entry %q in backup", name)
		}
		index++
		switch {
		case name == backupManifestEntry:
			raw, err := io.ReadAll(io.LimitReader(entry, 1<<20))
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(raw, &result.Manifest); err != nil {
				return nil, fmt.Errorf("invalid backup manifest: %w", err)
			}
			if result.Manifest.Format != backupManifestFormat {
				return nil, fmt.Errorf("unsupported backup manifest format %d", result.Manifest.Format)
			}
			for _, volume := range result.Manifest.Volumes {
				if !isBackupVolume(volume) {
					return nil, fmt.Errorf("backup contains unknown volume %q", volume)
				}
				expected = append(expected, backupVolumeEntryPrefix+volume+backupVolumeEntrySuffix)
			}
			expected = append(expected, backupRolePasswordEntry, backupDatabaseEntry)
		case strings.HasPrefix(name, backupVolumeEntryPrefix):
			if err := verifyTarStream(entry); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		case name == backupRolePasswordEntry:
			raw, err := io.ReadAll(io.LimitReader(entry, 4096))
			if err != nil {
				return nil, err
			}
			if value := string(raw); value != "" && !backupRolePassword.MatchString(value) {
				return nil, fmt.Errorf("backup role password has an unexpected format")
			}
		case name == backupDatabaseEntry:
			magic := make([]byte, 5)
			if _, err := io.ReadFull(entry, magic); err != nil || string(magic) != "PGDMP" {
				return nil, fmt.Errorf("backup database dump is not a pg_dump custom-format archive")
			}
			if _, err := io.Copy(io.Discard, entry); err != nil {
				return nil, err
			}
		}
	}
	if index != len(expected) {
		return nil, fmt.Errorf("backup is incomplete: missing %s", expected[index])
	}
	return &result, nil
}

func isBackupVolume(name string) bool {
	if isNativeBackupVolume(name) {
		return true
	}
	for _, volume := range backupVolumes {
		if volume.name == name {
			return true
		}
	}
	return false
}

func verifyTarStream(r io.Reader) error {
	archive := tar.NewReader(r)
	for {
		_, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("invalid volume archive: %w", err)
		}
		if _, err := io.Copy(io.Discard, archive); err != nil {
			return fmt.Errorf("invalid volume archive: %w", err)
		}
	}
	_, err := io.Copy(io.Discard, r)
	return err
}

func readRestoreKey(keyFile string) (string, error) {
	if keyFile != "" {
		absolute, err := filepath.Abs(keyFile)
		if err != nil {
			return "", err
		}
		return config.ReadBackupKey(absolute)
	}
	key, _, err := loadBackupKey(compose.New(assets.ComposeFS), false)
	return key, err
}

func runRestore(ctx context.Context, cmd *cobra.Command, path, keyFile string, dropForeign bool) error {
	out := cmd.OutOrStdout()
	key, err := readRestoreKey(keyFile)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Verifying %s...\n", path)
	verified, err := verifyBackupFile(path, key)
	if err != nil {
		var mismatch *backupKeyMismatchError
		if errors.As(err, &mismatch) {
			return fmt.Errorf("%w; pass --key-file with the key that made it (nothing was changed)", err)
		}
		return fmt.Errorf("backup verification failed; nothing was changed: %w", err)
	}
	manifest := verified.Manifest
	fmt.Fprintf(out, "Backup of %s taken %s by openneko %s verified.\n",
		manifest.Project, manifest.CreatedAt.Format("2006-01-02 15:04:05 UTC"), manifest.OpenNekoVersion)

	sup, mode, project, files, err := currentStackCompose(ctx)
	if err != nil {
		return err
	}
	stack := backupStack{sup: sup, project: project, files: files, external: !usesBundledDatabase(files)}
	restoreArgs := []string{"restore"}
	if !stack.external && manifest.Database.External {
		return errors.New("this backup is of an external database; restore it into an install that uses a database URL (nothing was changed)")
	}
	if stack.external {
		database, err := resolveStackDatabase(ctx, sup, mode, project)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Restoring into %s, from OpenNeko's database URL.\n", describeDatabaseURL(database.url))
		confirmed, err := confirmForeignObjects(ctx, stack, cmd.InOrStdin(), out, path, key, databaseNameOf(database.url), dropForeign)
		if err != nil {
			return err
		}
		if confirmed {
			restoreArgs = append(restoreArgs, "--drop-foreign-objects")
		}
	} else {
		fmt.Fprintf(out, "Restoring into the bundled neko-db of %s.\n", project)
	}

	fmt.Fprintln(out, "Stopping the stack...")
	if err := stack.compose(ctx, nil, os.Stdout, "stop"); err != nil {
		return err
	}
	// Creating (not starting) every container makes sure the project's
	// volumes exist with Compose's labels, e.g. after `openneko reset`.
	if err := stack.compose(ctx, nil, os.Stdout, "up", "--no-start"); err != nil {
		return fmt.Errorf("prepare stack volumes: %w", err)
	}
	image, err := stack.helperImage(ctx)
	if err != nil {
		return err
	}

	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	plain, err := newBackupDecrypter(file, key)
	if err != nil {
		return err
	}
	failed := func(step string, err error) error {
		return fmt.Errorf("restore failed while %s; the stack is stopped and may hold partially restored data. Re-run the restore once the cause is fixed: %w", step, err)
	}
	bundle := newBackupBundleReader(plain)
	rolePassword := ""
	databaseRestored := false
	for {
		name, entry, err := bundle.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return failed("reading the backup", err)
		}
		switch {
		case strings.HasPrefix(name, backupVolumeEntryPrefix):
			volume := strings.TrimSuffix(strings.TrimPrefix(name, backupVolumeEntryPrefix), backupVolumeEntrySuffix)
			dockerName, err := stack.volumeName(ctx, volume)
			if err != nil {
				return failed("locating volume "+volume, err)
			}
			if dockerName == "" {
				fmt.Fprintf(out, "Skipping volume %s: %s does not use it.\n", volume, project)
				continue
			}
			fmt.Fprintf(out, "Restoring volume %s...\n", volume)
			if err := stack.restoreVolume(ctx, image, dockerName, entry); err != nil {
				return failed("restoring volume "+volume, err)
			}
		case name == backupRolePasswordEntry:
			raw, err := io.ReadAll(io.LimitReader(entry, 4096))
			if err != nil {
				return failed("reading the backup", err)
			}
			rolePassword = string(raw)
		case name == backupDatabaseEntry && stack.external:
			if err := stack.databaseTool(ctx, entry, out, restoreArgs...); err != nil {
				return failed("restoring the database", err)
			}
			databaseRestored = true
		case name == backupDatabaseEntry:
			fmt.Fprintln(out, "Restoring neko-db...")
			if err := stack.compose(ctx, nil, os.Stdout, "up", "-d", "--wait", "--wait-timeout", "180", "--no-deps", "neko-db"); err != nil {
				return failed("starting neko-db", err)
			}
			if err := stack.restoreDatabase(ctx, entry, rolePassword); err != nil {
				return failed("restoring neko-db", err)
			}
			databaseRestored = true
		}
	}
	if !databaseRestored {
		return failed("reading the backup", errors.New("the database dump is missing"))
	}

	fmt.Fprintln(out, "Running the start steps...")
	if err := runStartSteps(ctx, sup, project, files, mode, nil); err != nil {
		return fmt.Errorf("restore completed but a start step failed: %w", err)
	}
	fmt.Fprintln(out, "Starting the stack...")
	if err := stack.compose(ctx, nil, os.Stdout, "up", "-d", "--wait", "--wait-timeout", "180"); err != nil {
		return fmt.Errorf("restore completed but the stack failed to start: %w", err)
	}
	fmt.Fprintf(out, "Restore complete from %s.\n", path)
	return nil
}

func (s backupStack) restoreVolume(ctx context.Context, image, volume string, archive io.Reader) error {
	return dockerStream(ctx, bufio.NewReaderSize(archive, 1<<20), io.Discard, "run", "--rm", "-i", "--network", "none",
		"--user", "0:0", "--entrypoint", "sh",
		"--mount", "type=volume,src="+volume+",dst=/target",
		image, "-ec", `find /target -mindepth 1 -delete
exec tar --numeric-owner -xpf - -C /target`)
}

// restoreDatabase replaces the neko database with the dump: the database is
// dropped and recreated empty, then pg_restore runs in a single transaction
// with no grants; serve-init grants the serve roles in the start steps. The role's password verifier from the backup is reinstated so it matches
// the restored config volume.
func (s backupStack) restoreDatabase(ctx context.Context, dump io.Reader, rolePassword string) error {
	recreate := `psql -X -q -v ON_ERROR_STOP=1 -v db="$POSTGRES_DB" -v owner="$POSTGRES_USER" -U "$POSTGRES_USER" -d postgres <<'SQL'
DROP DATABASE IF EXISTS :"db" WITH (FORCE);
CREATE DATABASE :"db" OWNER :"owner";
SQL`
	if err := s.compose(ctx, nil, io.Discard, "exec", "-T", "neko-db", "sh", "-ec", recreate); err != nil {
		return err
	}
	if err := s.compose(ctx, bufio.NewReaderSize(dump, 1<<20), io.Discard, "exec", "-T", "neko-db", "sh", "-ec",
		`exec pg_restore --clean --if-exists --no-owner --no-privileges --exit-on-error --single-transaction --no-password -U "$POSTGRES_USER" -d "$POSTGRES_DB"`); err != nil {
		return err
	}
	if rolePassword == "" {
		return nil
	}
	if !backupRolePassword.MatchString(rolePassword) {
		return fmt.Errorf("backup role password has an unexpected format")
	}
	_, err := s.psql(ctx, "ALTER ROLE CURRENT_USER PASSWORD '"+rolePassword+"'")
	return err
}

// confirmForeignObjects runs before the stack stops. It lists the objects
// that the restore would drop and that OpenNeko did not make, and goes on
// only with --drop-foreign-objects and the database name typed back.
func confirmForeignObjects(ctx context.Context, stack backupStack, in io.Reader, out io.Writer, path, key, database string, dropForeign bool) (bool, error) {
	foreign, err := stack.foreignObjects(ctx, path, key)
	if err != nil {
		return false, fmt.Errorf("check database %s before the restore; nothing was changed: %w", database, err)
	}
	return confirmForeignDrop(in, out, foreign, database, dropForeign)
}

func confirmForeignDrop(in io.Reader, out io.Writer, foreign []string, database string, dropForeign bool) (bool, error) {
	if len(foreign) == 0 {
		return false, nil
	}
	fmt.Fprintf(out, "The login owns %d objects in database %s that OpenNeko did not make:\n%s\n", len(foreign), database, indentList(foreign, len(foreign)))
	if !dropForeign {
		return false, fmt.Errorf("restore drops every object that the login owns, and these are not OpenNeko's. Give OpenNeko a database and a login of its own. To drop them anyway, run the restore again with --drop-foreign-objects. Nothing was changed")
	}
	fmt.Fprintf(out, "The restore drops these objects, and nothing brings them back. Type the database name (%s) to go on: ", database)
	line, err := bufio.NewReader(in).ReadString('\n')
	if strings.TrimSpace(line) != database || database == "" {
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		return false, errors.New("the database name does not match; nothing was changed")
	}
	return true, nil
}

func (s backupStack) foreignObjects(ctx context.Context, path, key string) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	plain, err := newBackupDecrypter(file, key)
	if err != nil {
		return nil, err
	}
	bundle := newBackupBundleReader(plain)
	for {
		name, entry, err := bundle.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the database dump is missing")
		}
		if err != nil {
			return nil, err
		}
		if name != backupDatabaseEntry {
			continue
		}
		var stdout strings.Builder
		if err := s.databaseTool(ctx, bufio.NewReaderSize(entry, 1<<20), &stdout, "foreign-objects"); err != nil {
			return nil, err
		}
		var foreign []string
		for _, line := range strings.Split(stdout.String(), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				foreign = append(foreign, line)
			}
		}
		return foreign, nil
	}
}

func databaseNameOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(u.Path, "/")
}

func describeDatabaseURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "the database that the URL names"
	}
	return fmt.Sprintf("database %s on %s", strings.TrimPrefix(u.Path, "/"), u.Host)
}
