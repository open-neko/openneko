package config

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSecretKeyFromTheVariableMakesNoFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(SecretKeyEnv, "operator-key")
	enc, err := EncryptValue(dir, "postgres://u:p@db/neko")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "secret-key")); !os.IsNotExist(err) {
		t.Fatalf("a supplied key must leave no secret-key file, stat: %v", err)
	}
	plain, err := MaybeDecryptValue(dir, enc)
	if err != nil || plain != "postgres://u:p@db/neko" {
		t.Fatalf("decrypt = %q, %v", plain, err)
	}
	fromVar, err := SigningSecret(dir, "label")
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv(SecretKeyEnv, "")
	if err := os.WriteFile(filepath.Join(dir, "secret-key"), []byte("operator-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fromFile, err := SigningSecret(dir, "label")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fromVar, fromFile) {
		t.Fatal("the key from the variable and the same key from the file must derive the same secret")
	}
}

func TestDatabaseURLSources(t *testing.T) {
	dir := t.TempDir()
	local := Local{DatabaseURL: "postgres://from-config"}
	if got, err := DatabaseURL(dir, local); err != nil || got != "postgres://from-config" {
		t.Fatalf("config.json source = %q, %v", got, err)
	}

	if runtime.GOOS != "windows" {
		if err := WriteLocalSecretCommands(dir, "printf postgres://from-command", ""); err != nil {
			t.Fatal(err)
		}
		if got, err := DatabaseURL(dir, local); err != nil || got != "postgres://from-command" {
			t.Fatalf("command source = %q, %v", got, err)
		}
		if raw, _ := os.ReadFile(filepath.Join(dir, "config.json")); bytes.Contains(raw, []byte(`"database_url"`)) {
			t.Fatalf("a command must replace the stored URL: %s", raw)
		}
	}

	file := filepath.Join(dir, "url")
	if err := os.WriteFile(file, []byte("postgres://from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(DatabaseURLEnv+"_FILE", file)
	if got, err := DatabaseURL(dir, local); err != nil || got != "postgres://from-file" {
		t.Fatalf("file source = %q, %v", got, err)
	}

	t.Setenv(DatabaseURLEnv, "postgres://from-variable")
	if got, err := DatabaseURL(dir, local); err != nil || got != "postgres://from-variable" {
		t.Fatalf("variable source = %q, %v", got, err)
	}
}

func TestSecretCommandFailureIsAnError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	t.Setenv(SecretKeyEnv+"_COMMAND", "exit 3")
	if _, err := SigningSecret(t.TempDir(), "label"); err == nil {
		t.Fatal("a failed command must not fall back to a new key")
	}
	if _, err := EncryptValue(t.TempDir(), "x"); err == nil {
		t.Fatal("a failed command must not make a key file")
	}
}
