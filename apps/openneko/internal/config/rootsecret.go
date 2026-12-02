package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/secretenv"
)

// The two root secrets of an install. Each one comes from its variable,
// else from the file that NAME_FILE names, else from the output of the
// command in NAME_COMMAND or in config.json, else from the config folder.
// A secret-key file in the config folder wins over a supplied key while it
// is there, because the stored secrets of the install need that key.
const (
	DatabaseURLEnv = "OPENNEKO_DATABASE_URL"
	SecretKeyEnv   = "OPENNEKO_SECRET_KEY"

	databaseURLCommandKey = "database_url_command"
	secretKeyCommandKey   = "secret_key_command"
)

var (
	commandMu     sync.Mutex
	commandOutput = map[string]string{}
)

// DatabaseURL returns OpenNeko's database URL, or "" when none is set.
func DatabaseURL(override string, local Local) (string, error) {
	v, err := suppliedSecret("OPENNEKO_DATABASE_URL", override, databaseURLCommandKey)
	if err != nil || v != "" {
		return v, err
	}
	return strings.TrimSpace(local.DatabaseURL), nil
}

// StoredDatabaseURL is DatabaseURL without the variable itself. A process
// that set the variable for a child reads its own URL here.
func StoredDatabaseURL(override string, local Local) (string, error) {
	v, err := suppliedFrom("OPENNEKO_DATABASE_URL", override, databaseURLCommandKey, false)
	if err != nil || v != "" {
		return v, err
	}
	return strings.TrimSpace(local.DatabaseURL), nil
}

// DatabaseURLSupplied tells whether the database URL comes from outside the
// config folder.
func DatabaseURLSupplied(override string) (bool, error) {
	v, err := suppliedSecret("OPENNEKO_DATABASE_URL", override, databaseURLCommandKey)
	return v != "", err
}

// SecretKeySupplied tells whether the secret-key comes from outside the
// config folder. OpenNeko then keeps no secret-key file.
func SecretKeySupplied(override string) (bool, error) {
	v, err := suppliedSecret("OPENNEKO_SECRET_KEY", override, secretKeyCommandKey)
	return v != "", err
}

// RetireSecretKeyFile deletes the secret-key file of the config folder when
// the supplied key is the same key. A different key in the file is an
// error, because the stored secrets of the install need the key in the file.
func RetireSecretKeyFile(override string) error {
	supplied, err := suppliedSecret("OPENNEKO_SECRET_KEY", override, secretKeyCommandKey)
	if err != nil || supplied == "" {
		return err
	}
	path := keyPath(override)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if stored := strings.TrimSpace(string(raw)); stored != "" && stored != supplied {
		return fmt.Errorf("the supplied secret-key is not the key in %s, and the stored secrets of this install need the key in that file. Supply that key, then start again", path)
	}
	return os.Remove(path)
}

// SuppliedRootSecrets returns each root secret that comes from outside the
// config folder, under its variable name. A parent passes them to its
// children in memory, so that a child runs no command.
func SuppliedRootSecrets(override string) (map[string]string, error) {
	out := map[string]string{}
	url, err := suppliedSecret("OPENNEKO_DATABASE_URL", override, databaseURLCommandKey)
	if err != nil {
		return nil, err
	}
	key, err := suppliedSecret("OPENNEKO_SECRET_KEY", override, secretKeyCommandKey)
	if err != nil {
		return nil, err
	}
	if url != "" {
		out[DatabaseURLEnv] = url
	}
	if key != "" {
		out[SecretKeyEnv] = key
	}
	return out, nil
}

func suppliedSecret(name, override, commandKey string) (string, error) {
	return suppliedFrom(name, override, commandKey, true)
}

func suppliedFrom(name, override, commandKey string, variable bool) (string, error) {
	if variable {
		if v := strings.TrimSpace(secretenv.Get(name)); v != "" {
			return v, nil
		}
	}
	if file := strings.TrimSpace(os.Getenv(name + "_FILE")); file != "" {
		raw, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("read %s_FILE: %w", name, err)
		}
		v := strings.TrimSpace(string(raw))
		if v == "" {
			return "", fmt.Errorf("%s_FILE (%s) is empty", name, file)
		}
		return v, nil
	}
	command := strings.TrimSpace(os.Getenv(name + "_COMMAND"))
	if command == "" {
		command = localCommand(override, commandKey)
	}
	if command == "" {
		return "", nil
	}
	return runSecretCommand(name, command)
}

func localCommand(override, key string) string {
	raw, err := os.ReadFile(filepath.Join(Dir(override), "config.json"))
	if err != nil {
		return ""
	}
	doc := map[string]any{}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	v, _ := doc[key].(string)
	return strings.TrimSpace(v)
}

func runSecretCommand(name, command string) (string, error) {
	commandMu.Lock()
	defer commandMu.Unlock()
	if v, ok := commandOutput[command]; ok {
		return v, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	shell, flag := "/bin/sh", "-c"
	if runtime.GOOS == "windows" {
		shell, flag = "cmd", "/C"
	}
	cmd := exec.CommandContext(ctx, shell, flag, command)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("the command for %s failed: %w", name, err)
	}
	v := strings.TrimSpace(out.String())
	if v == "" {
		return "", fmt.Errorf("the command for %s printed no value", name)
	}
	commandOutput[command] = v
	return v, nil
}

// WriteLocalSecretCommands stores the commands that print the root secrets.
// An empty command leaves its key as it is.
func WriteLocalSecretCommands(override, databaseURLCommand, secretKeyCommand string) error {
	return updateLocal(override, func(doc map[string]any) {
		if databaseURLCommand != "" {
			doc[databaseURLCommandKey] = databaseURLCommand
			delete(doc, "database_url")
		}
		if secretKeyCommand != "" {
			doc[secretKeyCommandKey] = secretKeyCommand
		}
	})
}
