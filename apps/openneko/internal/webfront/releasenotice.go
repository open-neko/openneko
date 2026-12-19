package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/internal/llm"
	"github.com/open-neko/neko/apps/openneko/internal/releasefeed"
)

const (
	releaseCheckEvery   = 24 * time.Hour
	releaseFetchTimeout = 15 * time.Second
	releaseStateName    = "release_check"
	releaseDismissName  = "release_dismissed"
	tickStateName       = "scheduler_tick"

	// InstallKindEnv names how this install was made: laptop, docker,
	// gcp-marketplace, aws-marketplace or azure-marketplace. A marketplace
	// template sets it.
	InstallKindEnv = "OPENNEKO_INSTALL_KIND"
)

var releaseFetch releasefeed.Fetcher = releasefeed.Fetch

// InstallKind is the kind of this install: the value of InstallKindEnv, else
// docker inside a container, else laptop.
func InstallKind() string {
	switch v := strings.ToLower(strings.TrimSpace(os.Getenv(InstallKindEnv))); v {
	case "laptop", "docker", "gcp-marketplace", "aws-marketplace", "azure-marketplace":
		return v
	}
	if llm.InContainer() {
		return "docker"
	}
	return "laptop"
}

type updateSteps struct {
	Kind  string   `json:"kind"`
	Label string   `json:"label"`
	Steps []string `json:"steps"`
}

func installUpdateSteps(kind, version string) updateSteps {
	switch kind {
	case "docker":
		return updateSteps{kind, "Docker install", []string{
			"On the server that runs OpenNeko, run openneko upgrade.",
			"If you start the containers yourself, set the image tag to v" + version + " and start the containers again.",
		}}
	case "gcp-marketplace":
		return updateSteps{kind, "Google Cloud install", []string{
			"Open the OpenNeko deployment in the Google Cloud project that holds OpenNeko.",
			"Set the image tag to v" + version + " and apply the change. The setup jobs run, then the new version starts.",
		}}
	case "aws-marketplace":
		return updateSteps{kind, "AWS install", []string{
			"Open CloudFormation in the AWS account that holds OpenNeko.",
			"Update the OpenNeko stack and set ImageTag to v" + version + ". The new tasks update the database, then start.",
		}}
	case "azure-marketplace":
		return updateSteps{kind, "Azure install", []string{
			"Open the resource group that holds OpenNeko in the Azure portal.",
			"Deploy the OpenNeko template again with the version v" + version + ". The secrets stay, and the new replicas update the database.",
		}}
	}
	return updateSteps{"laptop", "Install on a computer", []string{
		"On the computer that runs OpenNeko, open a terminal.",
		"Run openneko upgrade. OpenNeko makes a backup, updates itself and starts again.",
	}}
}

type releaseState struct {
	CheckedAt string               `json:"checkedAt,omitempty"`
	Latest    *releasefeed.Release `json:"latest,omitempty"`
}

func (a *API) installState(ctx context.Context, name string, into any) (time.Time, bool, error) {
	var raw []byte
	var at time.Time
	err := a.DB.QueryRow(ctx, `select value, updated_at from install_state where name = $1`, name).Scan(&raw, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return at, true, json.Unmarshal(raw, into)
}

func (a *API) saveInstallState(ctx context.Context, name string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = a.DB.Exec(ctx, `insert into install_state (name, value, updated_at) values ($1, $2::jsonb, now())
		on conflict (name) do update set value = excluded.value, updated_at = excluded.updated_at`, name, string(raw))
	return err
}

// CheckRelease reads the release feed at most once a day for the whole
// install. It fails silent: an install with no route out shows no notice
// and no error.
func (a *API) CheckRelease(ctx context.Context, now time.Time) {
	if !releasefeed.On(os.Getenv) {
		return
	}
	tag, err := a.DB.Exec(ctx, `insert into install_state (name, value, updated_at) values ($1, '{}'::jsonb, $2)
		on conflict (name) do update set updated_at = excluded.updated_at
		where install_state.updated_at <= $3`, releaseStateName, now, now.Add(-releaseCheckEvery))
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	fetchCtx, cancel := context.WithTimeout(ctx, releaseFetchTimeout)
	defer cancel()
	raw, err := releaseFetch(fetchCtx, releasefeed.Address(os.Getenv))
	if err != nil {
		return
	}
	latest, err := releasefeed.Parse(raw)
	if err != nil {
		return
	}
	body, err := json.Marshal(releaseState{CheckedAt: now.UTC().Format(time.RFC3339), Latest: &latest})
	if err != nil {
		return
	}
	_, _ = a.DB.Exec(ctx, `update install_state set value = $2::jsonb where name = $1`, releaseStateName, string(body))
}

func (a *API) recordTick(ctx context.Context, now time.Time) error {
	return a.saveInstallState(ctx, tickStateName, map[string]string{"at": now.UTC().Format(time.RFC3339)})
}

type releaseNotice struct {
	CheckOn bool                 `json:"checkOn"`
	Current string               `json:"current"`
	Update  *releasefeed.Release `json:"update"`
	Install updateSteps          `json:"install"`
}

func (a *API) adminReleaseNotice(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.settingsAdmin(w, r); !ok {
		return
	}
	ctx := r.Context()
	now := time.Now()
	on := releasefeed.On(os.Getenv)
	var state releaseState
	at, found, err := a.installState(ctx, releaseStateName, &state)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if on && !schedulerExternal() && (!found || now.Sub(at) >= releaseCheckEvery) {
		go a.CheckRelease(context.WithoutCancel(ctx), now)
	}
	out := releaseNotice{CheckOn: on, Current: a.Version, Install: installUpdateSteps(InstallKind(), "")}
	if on && state.Latest != nil && releasefeed.NewerThan(state.Latest.Version, a.Version) {
		var dismissed struct {
			Version string `json:"version"`
		}
		if _, _, err := a.installState(ctx, releaseDismissName, &dismissed); err != nil {
			a.fail(w, r, err)
			return
		}
		if dismissed.Version != state.Latest.Version {
			out.Update = state.Latest
			out.Install = installUpdateSteps(InstallKind(), state.Latest.Version)
		}
	}
	sendJSON(w, http.StatusOK, out)
}

func (a *API) adminReleaseNoticeDismiss(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.settingsAdmin(w, r); !ok {
		return
	}
	body, ok := readObjectBody(w, r)
	if !ok {
		return
	}
	v, _ := field(body, "version")
	version, _ := v.(string)
	parsed, valid := releasefeed.ParseVersion(version)
	if !valid {
		sendError(w, http.StatusBadRequest, "Name the version to dismiss.")
		return
	}
	if err := a.saveInstallState(r.Context(), releaseDismissName, map[string]string{"version": parsed.String()}); err != nil {
		a.fail(w, r, err)
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{"ok": true})
}
