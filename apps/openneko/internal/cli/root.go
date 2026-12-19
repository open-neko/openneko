// Package cli wires the cobra command tree.
//
// Exit code reference:
//
//	0  ok
//	1  generic error
//	2  usage error (missing args, unknown flag)
//	3  host not supported for the sandbox runtime
package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/open-neko/neko/apps/openneko/assets"
	"github.com/open-neko/neko/apps/openneko/internal/compose"
	"github.com/open-neko/neko/apps/openneko/internal/dockerproxy"
	"github.com/open-neko/neko/apps/openneko/internal/instance"
	"github.com/open-neko/neko/apps/openneko/internal/version"
)

// MaybeProxyToWeb is used by web-backed commands; if a web container is
// running and --local wasn't passed, the command re-executes inside the web
// container via docker exec. Returns (exitCode, true) when proxied, (0, false)
// when the caller should fall through to the local implementation.
func MaybeProxyToWeb(cmd *cobra.Command, run ...func(container string) int) (int, bool) {
	return maybeProxy(cmd, "web", run...)
}

func maybeProxy(cmd *cobra.Command, service string, run ...func(container string) int) (int, bool) {
	if local, _ := cmd.Flags().GetBool("local"); local {
		return 0, false
	}
	project := ""
	settings, ok, err := loadCurrentInstallation()
	if err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "openneko: cannot read selected installation: %v\n", err)
		return 1, true
	}
	if ok && settings.Native() {
		return 0, false
	}
	if ok {
		project = compose.ProjectNameForModeAndInstance(compose.Mode(settings.Mode), settings.Instance)
		if settings.Instance == "" {
			sup := compose.New(assets.ComposeFS)
			if saved, savedErr := sup.ProjectName(""); savedErr == nil && saved != "" {
				project = saved
			}
		}
	} else if instance.Current() != "" {
		fmt.Fprintf(cmd.ErrOrStderr(), "openneko: instance %q has not been configured; run `openneko --instance %s setup` first\n", instance.Current(), instance.Current())
		return 1, true
	}
	container, resolveErr := dockerproxy.ResolveRunningService(project, service)
	if resolveErr != nil {
		if project == "" && !errors.Is(resolveErr, dockerproxy.ErrAmbiguousServices) {
			// No packaged installation was selected: a source checkout runs
			// the command locally.
			return 0, false
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "openneko: cannot locate instance %s: %v\n", service, resolveErr)
		return 1, true
	}
	if container == "" {
		if project != "" {
			fmt.Fprintf(cmd.ErrOrStderr(), "openneko: %s for %s is not running; start the selected instance or pass --local\n", service, project)
			return 1, true
		}
		return 0, false
	}
	if project == "" {
		if name, named := namedInstanceFromContainer(container, service); named {
			fmt.Fprintf(cmd.ErrOrStderr(), "openneko: %s %s belongs to named instance %q; re-run with --instance %s\n", service, container, name, name)
			return 1, true
		}
	}
	if len(run) > 0 {
		return run[0](container), true
	}
	return dockerproxy.ProxyTo(container, os.Args[1:]), true
}

func namedInstanceFromContainer(container, service string) (string, bool) {
	suffix := "-" + service + "-1"
	project := strings.TrimSuffix(strings.TrimSpace(container), suffix)
	if project == container {
		return "", false
	}
	_, name, ok := compose.IdentityFromProjectName(project)
	return name, ok && name != ""
}

type exitErr struct {
	code int
	err  error
}

func (e *exitErr) Error() string {
	if e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e *exitErr) Unwrap() error { return e.err }

func WithExit(code int, err error) error {
	if code == 0 && err == nil {
		return nil
	}
	return &exitErr{code: code, err: err}
}

// ExitCodeFor returns the exit code carried by err, or 0 if no exitErr wraps it.
func ExitCodeFor(err error) int {
	var e *exitErr
	if errors.As(err, &e) {
		return e.code
	}
	return 0
}

// graphjinEngineChild tells whether cmd is a DeepORG engine that the
// network part of serve starts. The engine runs confined, where the config
// folder is out of reach, and takes its settings from its flags and stdin.
func graphjinEngineChild(cmd *cobra.Command) bool {
	child, err := cmd.Flags().GetBool("child")
	return err == nil && child && cmd.Parent() != nil && cmd.Parent().Name() == "graphjin"
}

func NewRoot() *cobra.Command {
	var selectedInstance string
	cmd := &cobra.Command{
		Use:   "openneko",
		Short: "OpenNeko operator CLI",
		Long: `openneko — supervises the OpenNeko stack.

Getting started: setup (guided install — preflight, bring-up, configure).
Solution packs: pack list, pack inspect, pack plan, pack install, pack status.
Skills and secrets: install (community skill from a git URL), secrets, doctor.
Stack ops:  instances, start, upgrade, stop, logs, status, backup, restore, storage, migrate, seed, reset.
DeepORG:   graphjin import.
Developer ops: eval.`,
		Version:       version.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if graphjinEngineChild(cmd) || cmd.Name() == agentRunnerCmd {
				return nil
			}
			if err := useServerInstall(cmd, selectedInstance); err != nil {
				return err
			}
			return activateInstallation(selectedInstance)
		},
	}
	cmd.SetVersionTemplate("{{.Version}}\n")
	// Commands such as pack and graphjin run inside the web container of a
	// Docker install; --local runs them on the host.
	cmd.PersistentFlags().Bool("local", false, "Force local execution; don't run the command in a running web container")
	cmd.PersistentFlags().StringVar(&selectedInstance, "instance", "", "Target a named OpenNeko installation")
	cmd.AddCommand(
		newSetupCmd(),
		newInstancesCmd(),
		newInstallCmd(),
		withDoctorReport(newDoctorCmd()),
		newSecretsCmd(),
		newPackCmd(),
		newVersionCmd(),
		newStartCmd(),
		newServeInitCmd(),
		newUpgradeCmd(),
		newStopCmd(),
		newStatusCmd(),
		newBackupCmd(),
		newRestoreCmd(),
		newStorageCmd(),
		newLogsCmd(),
		newMCPCmd(),
		newMigrateCmd(),
		newDatabaseCmd(),
		newSourceCmd(),
		newServeCmd(),
		newRunnerCmd(),
		newServeNetworkCmd(),
		newAgentRunnerCmd(),
		newNativeRunCmd(),
		newNativePrepareCmd(),
		newServerInstallCmd(),
		newWebCmd(),
		newSignInStateCmd(),
		newSetupKeyCmd(),
		newFilesCmd(),
		newSeedCmd(),
		newDemoAPICmd(),
		newGraphjinCmd(),
		newResetCmd(),
		newEvalCmd(),
		newJobsCmd(),
		newContainerInitCmd(),
		newReleaseCheckCmd(),
	)
	return cmd
}
