package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
)

type packAccessKey struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Rights     []string `json:"rights"`
	People     []string `json:"people"`
	ExpiresAt  *string  `json:"expiresAt"`
	LastUsedAt *string  `json:"lastUsedAt"`
}

type packAccessList struct {
	Service *struct {
		Label  string   `json:"label"`
		Rights []string `json:"rights"`
	} `json:"service"`
	Keys []packAccessKey `json:"keys"`
}

type packAccessIssued struct {
	Key            packAccessKey `json:"key"`
	Token          string        `json:"token"`
	SigningSecret  string        `json:"signingSecret"`
	Endpoint       string        `json:"endpoint"`
	EventsEndpoint string        `json:"eventsEndpoint"`
}

func newPackAccessCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "access",
		Short: "Manage the access keys of a pack's outside service",
	}
	path := func(packID string) string { return "/admin/packs/" + url.PathEscape(packID) + "/access" }
	run := func(body map[string]any, show func(io.Writer, []byte) error) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, args []string) error {
			if code, proxied := MaybeProxyToWeb(cmd); proxied {
				return WithExit(code, nil)
			}
			if len(args) > 1 {
				body["keyId"] = args[1]
			}
			raw, err := requestPackAPI(cmd.Context(), http.MethodPost, path(args[0]), body, nil)
			if err != nil {
				return err
			}
			return show(cmd.OutOrStdout(), raw)
		}
	}
	issued := func(out io.Writer, raw []byte) error {
		var r packAccessIssued
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		fmt.Fprintf(out, "Access key %s (%s)\n", r.Key.Name, r.Key.ID)
		fmt.Fprintln(out, "Copy the key now. OpenNeko shows it only once.")
		fmt.Fprintf(out, "  Key:      %s\n", r.Token)
		fmt.Fprintf(out, "  Door:     %s\n", r.Endpoint)
		if r.SigningSecret != "" {
			fmt.Fprintf(out, "  Events:   %s\n", r.EventsEndpoint)
			fmt.Fprintf(out, "  Signing secret: %s\n", r.SigningSecret)
		}
		return nil
	}
	done := func(text string) func(io.Writer, []byte) error {
		return func(out io.Writer, _ []byte) error {
			_, err := fmt.Fprintln(out, text)
			return err
		}
	}

	list := &cobra.Command{
		Use:   "list <pack>",
		Short: "List the live access keys of a pack",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code, proxied := MaybeProxyToWeb(cmd); proxied {
				return WithExit(code, nil)
			}
			var r packAccessList
			if _, err := requestPackAPI(cmd.Context(), http.MethodGet, path(args[0]), nil, &r); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if r.Service == nil {
				fmt.Fprintf(out, "Pack %s has no outside service.\n", args[0])
				return nil
			}
			fmt.Fprintf(out, "%s may ask for: %s\n", r.Service.Label, strings.Join(r.Service.Rights, ", "))
			if len(r.Keys) == 0 {
				fmt.Fprintln(out, "No access keys.")
			}
			for _, k := range r.Keys {
				ends := "no end date"
				if k.ExpiresAt != nil {
					ends = "ends " + *k.ExpiresAt
				}
				fmt.Fprintf(out, "  %s  %s  %s; %d people; %s\n", k.ID, k.Name, strings.Join(k.Rights, ", "), len(k.People), ends)
			}
			return nil
		},
	}

	var name, expires string
	var rights, people []string
	create := &cobra.Command{
		Use:   "create <pack>",
		Short: "Create an access key and show it once",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{"op": "create", "name": name, "people": people}
			if len(rights) > 0 {
				body["rights"] = rights
			}
			if expires != "" {
				body["expiresAt"] = expires
			}
			return run(body, issued)(cmd, args)
		},
	}
	create.Flags().StringVar(&name, "name", "", "the name of the key")
	create.Flags().StringSliceVar(&rights, "right", nil, "a right of the key; repeat it (default: every right that the pack asks for)")
	create.Flags().StringSliceVar(&people, "person", nil, "the email of a person that the service may act for; repeat it")
	create.Flags().StringVar(&expires, "expires", "", "the end date of the key, such as 2027-01-31")

	var listed []string
	setPeople := &cobra.Command{
		Use:   "people <pack> <key-id>",
		Short: "Set the people that the service of a key may act for",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return run(map[string]any{"op": "people", "people": listed}, done("The list of people is saved."))(cmd, args)
		},
	}
	setPeople.Flags().StringSliceVar(&listed, "person", nil, "the email of a person; repeat it; give none to clear the list")

	cmd.AddCommand(list, create, setPeople,
		&cobra.Command{
			Use:   "rotate <pack> <key-id>",
			Short: "Replace the key and its signing secret; the old key stops at once",
			Args:  cobra.ExactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				return run(map[string]any{"op": "rotate"}, issued)(cmd, args)
			},
		},
		&cobra.Command{
			Use:   "revoke <pack> <key-id>",
			Short: "Stop an access key",
			Args:  cobra.ExactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				return run(map[string]any{"op": "revoke"}, done("The key no longer works."))(cmd, args)
			},
		},
	)
	return cmd
}
