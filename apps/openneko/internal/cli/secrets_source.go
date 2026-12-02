package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/open-neko/neko/apps/openneko/internal/config"
)

func newSecretsSourceCmd() *cobra.Command {
	var databaseURLCommand, secretKeyCommand string
	cmd := &cobra.Command{
		Use:   "source",
		Short: "Name the commands that print OpenNeko's database URL and secret-key",
		Long: `OpenNeko has two root secrets: its database URL and its secret-key.
By default it keeps them in its config folder. This command stores, for
each one, a command that prints the secret, for example a call to your
secret manager. OpenNeko then runs the command at each start and keeps
the secret in no file.

The next start checks a supplied secret-key against the secret-key file of
the install. When they are the same key, it deletes the file. When they
differ, it stops and changes nothing.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if databaseURLCommand == "" && secretKeyCommand == "" {
				return errors.New("give --database-url-command, --secret-key-command, or both")
			}
			if err := config.WriteLocalSecretCommands("", databaseURLCommand, secretKeyCommand); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if databaseURLCommand != "" {
				fmt.Fprintln(out, "OpenNeko reads its database URL from the command. The stored URL is removed from config.json.")
			}
			if secretKeyCommand != "" {
				fmt.Fprintln(out, "OpenNeko reads its secret-key from the command.")
			}
			fmt.Fprintln(out, "Run `openneko start` to apply the change.")
			return nil
		},
	}
	cmd.Flags().StringVar(&databaseURLCommand, "database-url-command", "", "Command that prints OpenNeko's postgres:// database URL")
	cmd.Flags().StringVar(&secretKeyCommand, "secret-key-command", "", "Command that prints the secret-key of this install")
	return cmd
}
