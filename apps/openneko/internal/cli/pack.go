package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

type packListEntry struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Installed bool   `json:"installed"`
}

type packStatusResponse struct {
	PackID         string                        `json:"packId"`
	Version        string                        `json:"version"`
	Status         string                        `json:"status"`
	Readiness      map[string]packReadinessEntry `json:"readiness"`
	ReadinessHints map[string]string             `json:"readinessHints"`
	InstalledAt    *string                       `json:"installedAt"`
	LastError      *string                       `json:"lastError"`
}

type packDoctorResponse struct {
	PackID string `json:"packId"`
	Status string `json:"status"`
	Checks []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Detail string `json:"detail"`
	} `json:"checks"`
}

func newPackCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pack",
		Short: "Install and manage application-specific solution packs",
	}
	cmd.AddCommand(
		newPackUploadCmd(),
		newPackReviewCmd(),
		newPackListCmd(),
		newPackInspectCmd(),
		newPackPlanCmd(),
		newPackInstallCmd(),
		newPackStatusCmd(),
		newPackManageCmd(),
		newPackDoctorCmd(),
		newPackConfigureCmd(),
		newPackUpgradeCmd(),
		newPackUninstallCmd(),
		newPackAccessCmd(),
	)
	return cmd
}

func newPackManageCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "manage <pack>",
		Aliases: []string{"overview"},
		Short:   "Show pack health and common administration commands",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code, proxied := MaybeProxyToWeb(cmd); proxied {
				return WithExit(code, nil)
			}
			packID := args[0]
			var status packStatusResponse
			statusRaw, err := requestPackAPI(cmd.Context(), http.MethodGet, "/admin/packs/"+url.PathEscape(packID)+"/status", nil, &status)
			if err != nil {
				return err
			}
			var doctor packDoctorResponse
			doctorRaw, err := requestPackAPI(cmd.Context(), http.MethodGet, "/admin/packs/"+url.PathEscape(packID)+"/doctor", nil, &doctor)
			if err != nil {
				return err
			}
			if output == "json" {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]json.RawMessage{
					"status": statusRaw,
					"doctor": doctorRaw,
				})
			}
			writePackStatus(cmd.OutOrStdout(), status)
			fmt.Fprintln(cmd.OutOrStdout(), "Health checks:")
			for _, check := range doctor.Checks {
				fmt.Fprintf(cmd.OutOrStdout(), "  %s: %s — %s\n", packCheckLabel(check.ID, check.Status), check.Status, check.Detail)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Common tasks:")
			fmt.Fprintf(cmd.OutOrStdout(), "  Recheck connection: openneko pack doctor %s\n", packID)
			fmt.Fprintf(cmd.OutOrStdout(), "  Update credentials: openneko pack configure %s\n", packID)
			fmt.Fprintf(cmd.OutOrStdout(), "  Apply an update:    openneko pack upgrade %s\n", packID)
			fmt.Fprintf(cmd.OutOrStdout(), "  Remove safely:      openneko pack uninstall %s\n", packID)
			return nil
		},
	}
	addPackOutputFlag(cmd, &output)
	return cmd
}

func newPackDoctorCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "doctor <pack>",
		Short: "Recheck pack connectivity, permissions, and capability readiness",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code, proxied := MaybeProxyToWeb(cmd); proxied {
				return WithExit(code, nil)
			}
			var response packDoctorResponse
			raw, err := requestPackAPI(cmd.Context(), http.MethodGet, "/admin/packs/"+url.PathEscape(args[0])+"/doctor", nil, &response)
			if err != nil {
				return err
			}
			if output == "json" {
				_, err = cmd.OutOrStdout().Write(append(raw, '\n'))
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", response.PackID, response.Status)
			for _, check := range response.Checks {
				fmt.Fprintf(cmd.OutOrStdout(), "  %s: %s — %s\n", packCheckLabel(check.ID, check.Status), check.Status, check.Detail)
			}
			return nil
		},
	}
	addPackOutputFlag(cmd, &output)
	return cmd
}

func newPackConfigureCmd() *cobra.Command {
	var generic packRequestOptions
	var output string
	cmd := &cobra.Command{
		Use:   "configure <pack>",
		Short: "Update pack configuration or credentials and re-run readiness checks",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code, proxied := MaybeProxyToWeb(cmd); proxied {
				return WithExit(code, nil)
			}
			return runReviewedPack(cmd, args[0], "configure", generic, output)
		},
	}
	addPackRequestFlags(cmd, &generic)
	addPackOutputFlag(cmd, &output)
	return cmd
}

func newPackUpgradeCmd() *cobra.Command {
	var generic packRequestOptions
	var output string
	cmd := &cobra.Command{
		Use:   "upgrade <pack>",
		Short: "Apply an available pack version while preserving operator changes",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code, proxied := MaybeProxyToWeb(cmd); proxied {
				return WithExit(code, nil)
			}
			return runReviewedPack(cmd, args[0], "upgrade", generic, output)
		},
	}
	addPackRequestFlags(cmd, &generic)
	addPackOutputFlag(cmd, &output)
	return cmd
}

func newPackUninstallCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "uninstall <pack>",
		Short: "Safely remove unchanged pack configuration while retaining history and data",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code, proxied := MaybeProxyToWeb(cmd); proxied {
				return WithExit(code, nil)
			}
			body := map[string]any{"idempotencyKey": uuid.NewString()}
			var response packStatusResponse
			raw, err := requestPackAPI(cmd.Context(), http.MethodPost, "/admin/packs/"+url.PathEscape(args[0])+"/uninstall", body, &response)
			if err != nil {
				return err
			}
			if output == "json" {
				_, err = cmd.OutOrStdout().Write(append(raw, '\n'))
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "uninstalled %s@%s (history and data retained)\n", response.PackID, response.Version)
			return nil
		},
	}
	addPackOutputFlag(cmd, &output)
	return cmd
}

func newPackListCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List first-party and uploaded solution packs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if code, proxied := MaybeProxyToWeb(cmd); proxied {
				return WithExit(code, nil)
			}
			var response struct {
				Packs []packListEntry `json:"packs"`
			}
			raw, err := requestPackAPI(cmd.Context(), http.MethodGet, "/admin/packs", nil, &response)
			if err != nil {
				return err
			}
			if output == "json" {
				_, err = cmd.OutOrStdout().Write(append(raw, '\n'))
				return err
			}
			if len(response.Packs) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "no solution packs are available")
				return nil
			}
			for _, entry := range response.Packs {
				state := "available"
				if entry.Installed {
					state = "installed"
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\t%s\n", entry.ID, entry.Name, entry.Version, state)
			}
			return nil
		},
	}
	addPackOutputFlag(cmd, &output)
	return cmd
}

func newPackInspectCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "inspect <pack>",
		Short: "Show a pack's metadata, requirements, and permissions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code, proxied := MaybeProxyToWeb(cmd); proxied {
				return WithExit(code, nil)
			}
			path := "/admin/packs/" + url.PathEscape(args[0]) + "/inspect"
			var response struct {
				Manifest struct {
					Metadata struct {
						ID        string `json:"id"`
						Name      string `json:"name"`
						Version   string `json:"version"`
						Publisher string `json:"publisher"`
						Category  string `json:"category"`
					} `json:"metadata"`
					Inputs []struct {
						Key      string `json:"key"`
						Type     string `json:"type"`
						Required bool   `json:"required"`
						Discover bool   `json:"discover"`
					} `json:"inputs"`
				} `json:"manifest"`
				Permissions map[string]string `json:"permissions"`
			}
			raw, err := requestPackAPI(cmd.Context(), http.MethodGet, path, nil, &response)
			if err != nil {
				return err
			}
			if output == "json" {
				_, err = cmd.OutOrStdout().Write(append(raw, '\n'))
				return err
			}
			meta := response.Manifest.Metadata
			fmt.Fprintf(cmd.OutOrStdout(), "%s (%s)\nVersion: %s\nPublisher: %s\nCategory: %s\n", meta.Name, meta.ID, meta.Version, meta.Publisher, meta.Category)
			if len(response.Permissions) > 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "Permissions:")
				keys := make([]string, 0, len(response.Permissions))
				for key := range response.Permissions {
					keys = append(keys, key)
				}
				sort.Strings(keys)
				for _, key := range keys {
					fmt.Fprintf(cmd.OutOrStdout(), "  %s: %s\n", key, response.Permissions[key])
				}
			}
			var required []string
			for _, input := range response.Manifest.Inputs {
				if input.Required && !input.Discover {
					required = append(required, input.Key)
				}
			}
			if len(required) > 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "Required configuration: %s\n", strings.Join(required, ", "))
			}
			return nil
		},
	}
	addPackOutputFlag(cmd, &output)
	return cmd
}

func newPackPlanCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "plan <pack>",
		Short: "Preview the artifact changes for a pack install or upgrade",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code, proxied := MaybeProxyToWeb(cmd); proxied {
				return WithExit(code, nil)
			}
			var response struct {
				PackID  string `json:"packId"`
				Version string `json:"version"`
				Hash    string `json:"hash"`
				Entries []struct {
					Action    string `json:"action"`
					Kind      string `json:"kind"`
					Key       string `json:"key"`
					TargetRef string `json:"targetRef"`
					Reason    string `json:"reason"`
				} `json:"entries"`
			}
			raw, err := requestPackAPI(cmd.Context(), http.MethodGet, "/admin/packs/"+url.PathEscape(args[0])+"/plan", nil, &response)
			if err != nil {
				return err
			}
			if output == "json" {
				_, err = cmd.OutOrStdout().Write(append(raw, '\n'))
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", response.PackID, response.Version)
			for _, entry := range response.Entries {
				suffix := ""
				if entry.Reason != "" {
					suffix = " (" + entry.Reason + ")"
				}
				fmt.Fprintf(cmd.OutOrStdout(), "  %-8s %-14s %s%s\n", entry.Action, entry.Kind, entry.TargetRef, suffix)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Plan: %s\n", response.Hash)
			return nil
		},
	}
	addPackOutputFlag(cmd, &output)
	return cmd
}

func newPackStatusCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "status <pack>",
		Short: "Show pack installation and capability readiness",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code, proxied := MaybeProxyToWeb(cmd); proxied {
				return WithExit(code, nil)
			}
			var response packStatusResponse
			raw, err := requestPackAPI(cmd.Context(), http.MethodGet, "/admin/packs/"+url.PathEscape(args[0])+"/status", nil, &response)
			if err != nil {
				return err
			}
			if output == "json" {
				_, err = cmd.OutOrStdout().Write(append(raw, '\n'))
				return err
			}
			writePackStatus(cmd.OutOrStdout(), response)
			return nil
		},
	}
	addPackOutputFlag(cmd, &output)
	return cmd
}

func newPackInstallCmd() *cobra.Command {
	var generic packRequestOptions
	var output string
	cmd := &cobra.Command{
		Use:   "install <pack>",
		Short: "Install every artifact in a solution pack",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code, proxied := MaybeProxyToWeb(cmd); proxied {
				return WithExit(code, nil)
			}
			return runReviewedPack(cmd, args[0], "install", generic, output)
		},
	}
	addPackRequestFlags(cmd, &generic)
	addPackOutputFlag(cmd, &output)
	return cmd
}

func addPackOutputFlag(cmd *cobra.Command, output *string) {
	cmd.Flags().StringVarP(output, "output", "o", "text", "Output format: text or json")
	cmd.PreRunE = func(_ *cobra.Command, _ []string) error {
		if *output != "text" && *output != "json" {
			return errors.New("--output must be text or json")
		}
		return nil
	}
}

func writePackStatus(out io.Writer, response packStatusResponse) {
	fmt.Fprintf(out, "%s@%s: %s\n", response.PackID, response.Version, response.Status)
	writePackReadiness(out, response.Readiness, response.ReadinessHints)
	if response.LastError != nil && *response.LastError != "" {
		fmt.Fprintf(out, "Last error: %s\n", *response.LastError)
	}
}

func packCheckLabel(id, status string) string {
	if status != "optional" {
		return id
	}
	if _, area, ok := strings.Cut(id, "-"); ok && area != "" {
		return "write actions for " + area
	}
	return "write actions"
}

type packReadinessEntry struct {
	Status   string  `json:"status"`
	Reason   *string `json:"reason"`
	Optional bool    `json:"optional"`
}

func writePackReadiness(out io.Writer, readiness map[string]packReadinessEntry, hints map[string]string) {
	keys := make([]string, 0, len(readiness))
	for key := range readiness {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := readiness[key]
		status := value.Status
		if value.Optional && status == "blocked" {
			status = "optional"
		}
		reason := ""
		if value.Reason != nil && *value.Reason != "" && *value.Reason != value.Status {
			reason = " — " + packReadinessReason(*value.Reason, hints)
		}
		label := key
		if value.Optional {
			label = "write actions"
		}
		fmt.Fprintf(out, "  %s: %s%s\n", label, status, reason)
	}
}

func packReadinessReason(reason string, hints map[string]string) string {
	if hint, ok := hints[reason]; ok {
		return hint
	}
	switch reason {
	case "graphjin_version_unsupported":
		return "available after the required DeepORG update"
	default:
		return strings.ReplaceAll(reason, "_", " ")
	}
}

func requestPackAPI(ctx context.Context, method, path string, body any, destination any) ([]byte, error) {
	return requestWebAdminAPI(ctx, "pack service", method, path, body, destination)
}

func requestWebAdminAPI(ctx context.Context, service, method, path string, body any, destination any) ([]byte, error) {
	socket := webAdminSocket()
	return requestAPI(ctx, service, "http://web"+path, webAdminClient(socket), func(err error) error { return webAdminUnreachable(socket, err) }, method, body, destination)
}

// apiWait is longer than the ten minutes that web waits for DeepORG to
// serve a changed configuration.
const apiWait = 11 * time.Minute

func requestAPI(ctx context.Context, service, endpoint string, client *http.Client, unreachable func(error) error, method string, body any, destination any) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		if archive, ok := body.([]byte); ok {
			reader = bytes.NewReader(archive)
		} else {
			encoded, err := json.Marshal(body)
			if err != nil {
				return nil, err
			}
			reader = bytes.NewReader(encoded)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, apiWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		if _, ok := body.([]byte); ok {
			req.Header.Set("Content-Type", "application/zip")
		}
	}
	res, err := client.Do(req)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("%s gave no answer in %s; the change can still be in progress, so check `openneko status` before a second try", service, apiWait)
	}
	if err != nil {
		return nil, unreachable(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var errorBody struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &errorBody)
		if errorBody.Error == "" {
			errorBody.Error = strings.TrimSpace(string(raw))
		}
		if errorBody.Error == "" {
			errorBody.Error = http.StatusText(res.StatusCode)
		}
		return nil, fmt.Errorf("%s: %s (HTTP %s)", service, errorBody.Error, strconv.Itoa(res.StatusCode))
	}
	if destination != nil {
		if err := json.Unmarshal(raw, destination); err != nil {
			return nil, fmt.Errorf("%s returned invalid JSON: %w", service, err)
		}
	}
	return raw, nil
}
