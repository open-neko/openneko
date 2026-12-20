package webfront

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-neko/neko/apps/openneko/assets"
	"github.com/open-neko/neko/apps/openneko/internal/db"
	"github.com/open-neko/neko/apps/openneko/internal/diagreport"
	"github.com/open-neko/neko/apps/openneko/internal/jobs"
	"github.com/open-neko/neko/apps/openneko/internal/llm"
	"github.com/open-neko/neko/apps/openneko/internal/releasefeed"
	"github.com/open-neko/neko/apps/openneko/internal/statestore"
)

const diagnosisProbeTimeout = 3 * time.Second

var diagnosisDial = func(ctx context.Context, address string) error {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", address)
	if err != nil {
		return err
	}
	return conn.Close()
}

// Diagnosis builds the part of the diagnosis report that web knows. Every
// line goes through the report's redaction pass.
func (a *API) Diagnosis(ctx context.Context, orgID string, salt []byte, now time.Time) *diagreport.Report {
	rep := diagreport.NewSalt(salt)
	a.diagnosisInstall(rep, now)
	a.diagnosisDatabase(ctx, rep)
	a.diagnosisRoles(ctx, rep, orgID)
	a.diagnosisScheduler(ctx, rep, now)
	a.diagnosisSharedFolders(ctx, rep)
	a.diagnosisPacks(ctx, rep, orgID)
	a.diagnosisJobs(ctx, rep, now)
	a.diagnosisProviders(ctx, rep, orgID)
	a.diagnosisCounts(ctx, rep, orgID)
	return rep
}

func (a *API) diagnosisInstall(rep *diagreport.Report, now time.Time) {
	const s = "OpenNeko"
	rep.Add(s, "created", now.UTC().Format(time.RFC3339))
	rep.Add(s, "version", a.Version)
	rep.Add(s, "install kind", InstallKind())
	mode, _ := SchedulerMode()
	rep.Add(s, "scheduler", mode)
	store := strings.ToLower(strings.TrimSpace(os.Getenv("OPENNEKO_STATE_STORE")))
	if store == "" {
		store = "local"
	}
	rep.Add(s, "state store", store)
	rep.Add(s, "operating system", runtime.GOOS)
	rep.Add(s, "architecture", runtime.GOARCH)
	rep.Add(s, "go", runtime.Version())
	if releasefeed.On(os.Getenv) {
		rep.Add(s, "update check", "on")
	} else {
		rep.Add(s, "update check", "off")
	}
}

func (a *API) diagnosisDatabase(ctx context.Context, rep *diagreport.Report) {
	const s = "Database"
	pingCtx, cancel := context.WithTimeout(ctx, diagnosisProbeTimeout)
	defer cancel()
	if err := a.DB.Ping(pingCtx); err != nil {
		rep.Add(s, "database", "does not answer")
		return
	}
	rep.Add(s, "database", "answers")
	var applied int
	var last *string
	if err := a.DB.QueryRow(ctx, `select count(*)::int, max(name) from schema_migrations`).Scan(&applied, &last); err == nil {
		rep.Addf(s, "migrations applied", "%d", applied)
		if last != nil {
			rep.Add(s, "last migration", *last)
		}
	}
	if st, err := (&db.Migrator{FS: assets.MigrationsFS, Dir: "migrations"}).Status(ctx, a.DB); err == nil {
		rep.Addf(s, "migrations pending", "%d", len(st.Pending))
		rep.Addf(s, "migrations unknown", "%d", len(st.Unknown))
	}
}

func (a *API) diagnosisRoles(ctx context.Context, rep *diagreport.Report, orgID string) {
	const s = "Roles"
	rep.Add(s, "core", "running")
	for _, svc := range a.externalServices() {
		field := map[string]string{"agent-confinement": "runner", "file-store": "file store", "sandbox": "sandbox", "computer": "computer"}[svc.id]
		if field == "" {
			continue
		}
		st := statusOf(ctx, orgID, svc)
		rep.Add(s, field, st.State+": "+st.Detail)
	}
	if c := embeddingConfig(); c != nil {
		rep.Add(s, "embedding", "set")
	} else {
		rep.Add(s, "embedding", "off")
	}
	source, err := a.loadDataSource(ctx, orgID)
	switch {
	case err != nil:
		rep.Add(s, "data", "the data source setting cannot be read")
	case source == nil:
		rep.Add(s, "data", "off: no DeepORG server is set")
	default:
		rep.Add(s, "data", "DeepORG "+reachable(ctx, source.graphqlURL)+", at "+source.graphqlURL)
	}
}

func reachable(ctx context.Context, raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return "the address is not valid"
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	if port == "" {
		return "the address names no port"
	}
	probeCtx, cancel := context.WithTimeout(ctx, diagnosisProbeTimeout)
	defer cancel()
	if err := diagnosisDial(probeCtx, net.JoinHostPort(u.Hostname(), port)); err != nil {
		return "not reachable"
	}
	return "reachable"
}

func (a *API) diagnosisScheduler(ctx context.Context, rep *diagreport.Report, now time.Time) {
	const s = "Scheduler"
	if h, ok := a.schedulerHealth(now); ok {
		rep.Add(s, "scheduler state", h.Status)
		if h.LastSuccessAt != nil {
			rep.Add(s, "last success", *h.LastSuccessAt)
		}
		rep.Addf(s, "consecutive failures", "%d", h.ConsecutiveFailures)
		if h.LastError != nil {
			rep.Add(s, "scheduler error", *h.LastError)
		}
	}
	var tick struct {
		At string `json:"at"`
	}
	if _, found, err := a.installState(ctx, tickStateName, &tick); err == nil && found && tick.At != "" {
		rep.Add(s, "last tick", tick.At)
	} else if schedulerExternal() {
		rep.Add(s, "last tick", "no tick yet")
	}
}

func (a *API) diagnosisSharedFolders(ctx context.Context, rep *diagreport.Report) {
	if a.Shared == nil {
		return
	}
	skipped, err := statestore.SkippedFiles(ctx, a.DB)
	if err != nil {
		rep.Add("OpenNeko", "shared files passed over", "cannot read")
		return
	}
	rep.Addf("OpenNeko", "shared files passed over", "%d", len(skipped))
}

func (a *API) diagnosisPacks(ctx context.Context, rep *diagreport.Report, orgID string) {
	const s = "Packs"
	builtin := map[string]bool{}
	if ids, err := embeddedPackDirs(packsEmbeddedRoot()); err == nil {
		for _, id := range ids {
			builtin[id] = true
		}
	}
	rows, err := a.DB.Query(ctx, `select distinct on (pack_id) pack_id, version, status, last_error from pack_install
		where org_id = $1 order by pack_id, created_at desc`, orgID)
	if err != nil {
		rep.Add(s, "pack health", "the pack list cannot be read")
		return
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id, version, status string
		var lastError *string
		if err := rows.Scan(&id, &version, &status, &lastError); err != nil {
			continue
		}
		n++
		name := id
		if !builtin[id] {
			name = "uploaded pack " + rep.Redactor().HostCode(id)
		}
		rep.Add(s, "pack", fmt.Sprintf("%s %s: %s", name, version, status))
		if lastError != nil {
			rep.Redactor().AllowLabel(name)
			rep.Add(s, "pack health", name+": "+*lastError)
		}
	}
	if n == 0 {
		rep.Add(s, "pack", "none installed")
	}
}

func (a *API) diagnosisJobs(ctx context.Context, rep *diagreport.Report, now time.Time) {
	const s = "Jobs"
	table := pgx.Identifier{jobs.DefaultSchema, "river_job"}.Sanitize()
	var waiting, running, retrying, scheduled, failed int
	err := a.DB.QueryRow(ctx, `select
		count(*) filter (where state = 'available')::int,
		count(*) filter (where state = 'running')::int,
		count(*) filter (where state = 'retryable')::int,
		count(*) filter (where state = 'scheduled')::int,
		count(*) filter (where state = 'discarded' and finalized_at > $1)::int
		from `+table, now.Add(-24*time.Hour)).Scan(&waiting, &running, &retrying, &scheduled, &failed)
	if err != nil {
		rep.Add(s, "recent error", "the job queue cannot be read")
		return
	}
	rep.Addf(s, "jobs waiting", "%d", waiting)
	rep.Addf(s, "jobs running", "%d", running)
	rep.Addf(s, "jobs retrying", "%d", retrying)
	rep.Addf(s, "jobs scheduled", "%d", scheduled)
	rep.Addf(s, "jobs failed (24h)", "%d", failed)
	rows, err := a.DB.Query(ctx, `select kind, count(*)::int from `+table+`
		where state = 'discarded' and finalized_at > $1 group by kind order by 2 desc, 1 limit 20`, now.Add(-24*time.Hour))
	if err == nil {
		for rows.Next() {
			var kind string
			var n int
			if rows.Scan(&kind, &n) == nil {
				rep.Addf(s, "failed job kind", "%s: %d", kind, n)
			}
		}
		rows.Close()
	}
	for _, kind := range jobs.Kinds() {
		rep.Redactor().AllowLabel(kind)
	}
	rows, err = a.DB.Query(ctx, `select kind, coalesce(errors[array_length(errors, 1)]->>'error', '') from `+table+`
		where state in ('discarded', 'retryable') and coalesce(finalized_at, attempted_at) > $1
		order by coalesce(finalized_at, attempted_at) desc limit 10`, now.Add(-24*time.Hour))
	if err == nil {
		for rows.Next() {
			var kind, msg string
			if rows.Scan(&kind, &msg) == nil && msg != "" {
				rep.Add(s, "recent error", kind+": "+msg)
			}
		}
		rows.Close()
	}
}

func (a *API) diagnosisProviders(ctx context.Context, rep *diagreport.Report, orgID string) {
	const s = "Model providers"
	rows, err := a.DB.Query(ctx, `select provider, coalesce(model, ''), config::text, enabled from llm_provider_config where org_id = $1 order by provider`, orgID)
	if err != nil {
		rep.Add(s, "provider", "the provider settings cannot be read")
		return
	}
	type entry struct {
		provider, model string
		config          map[string]any
		enabled         bool
	}
	var list []entry
	for rows.Next() {
		var e entry
		var raw string
		if err := rows.Scan(&e.provider, &e.model, &raw, &e.enabled); err != nil {
			continue
		}
		_ = json.Unmarshal([]byte(raw), &e.config)
		list = append(list, e)
	}
	rows.Close()
	if len(list) == 0 {
		rep.Add(s, "provider", "none set")
		return
	}
	seen := map[string]bool{}
	sort.SliceStable(list, func(i, j int) bool { return list[i].provider < list[j].provider })
	for _, e := range list {
		if seen[e.provider] || !llm.IsModelProvider(e.provider) {
			continue
		}
		seen[e.provider] = true
		state := "on"
		if !e.enabled {
			state = "off"
		}
		rep.Add(s, "provider", e.provider+" ("+state+")")
		rt, err := llm.ResolveRuntime(e.provider, e.model, e.config)
		if err != nil || rt.BaseURL == "" {
			rep.Add(s, "provider settings", e.provider+": not complete")
			continue
		}
		rep.Add(s, "provider reachable", e.provider+": "+reachable(ctx, rt.BaseURL))
	}
}

func (a *API) diagnosisCounts(ctx context.Context, rep *diagreport.Report, orgID string) {
	const s = "Counts"
	var orgs, users, sources, workflows, bots int
	err := a.DB.QueryRow(ctx, `select
		(select count(*)::int from organization),
		(select count(*)::int from app_user where org_id = $1 and disabled_at is null),
		(select count(*)::int from data_source where org_id = $1 and enabled),
		(select count(*)::int from workflow_definition where org_id = $1),
		(select count(*)::int from bot where org_id = $1)`, orgID).Scan(&orgs, &users, &sources, &workflows, &bots)
	if err != nil {
		return
	}
	rep.Addf(s, "organizations", "%d", orgs)
	rep.Addf(s, "active users", "%d", users)
	rep.Addf(s, "data sources", "%d", sources)
	rep.Addf(s, "workflows", "%d", workflows)
	rep.Addf(s, "bots", "%d", bots)
}

func (a *API) adminDiagnosis(w http.ResponseWriter, r *http.Request) {
	act, ok := a.settingsAdmin(w, r)
	if !ok {
		return
	}
	now := time.Now()
	rep := a.Diagnosis(r.Context(), act.OrgID, nil, now)
	sendJSON(w, http.StatusOK, map[string]any{
		"report":   rep.Text(),
		"fileName": "openneko-diagnosis-" + now.UTC().Format("20060102-150405") + ".txt",
	})
}

// serveDiagnosisSections gives the CLI the web part of the report. The
// salt lets the CLI give a host the same code in its own part.
func (a *API) serveDiagnosisSections(w http.ResponseWriter, r *http.Request, act actor) {
	salt, _ := hex.DecodeString(r.URL.Query().Get("salt"))
	raw, err := a.Diagnosis(r.Context(), act.OrgID, salt, time.Now()).JSON()
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}
