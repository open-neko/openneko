package cli

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/config"
	"github.com/open-neko/neko/apps/openneko/internal/db"
	"github.com/open-neko/neko/apps/openneko/internal/runnerlink"
	"github.com/open-neko/neko/apps/openneko/internal/statestore"
	"github.com/open-neko/neko/apps/openneko/internal/webfront"
)

// schedulerDoctor reports how the timed work runs. With an outside
// scheduler it also lists what a serverless install still lacks, and
// reports true when something is missing.
func schedulerDoctor(out io.Writer, getenv func(string) string) bool {
	mode, err := webfront.SchedulerMode()
	if err != nil {
		fmt.Fprintf(out, "scheduler: FAIL — %v\n", err)
		return true
	}
	if mode != "external" {
		fmt.Fprintln(out, "scheduler: inside OpenNeko (the default for a laptop or a server)")
		return false
	}
	fmt.Fprintf(out, "scheduler: outside OpenNeko; the platform scheduler calls POST %s\n", webfront.TickPath)
	set := func(name string) bool { return strings.TrimSpace(getenv(name)) != "" }
	var missing []string
	if !set("OPENNEKO_JOBS_WAKE_TOKEN") {
		missing = append(missing, "OPENNEKO_JOBS_WAKE_TOKEN is not set, so web does not start and no scheduled work runs")
	}
	if !set(config.DatabaseURLEnv) && !set("NEKO_PG_HOST") {
		missing = append(missing, "no database is named: set "+config.DatabaseURLEnv+" or NEKO_PG_HOST")
	}
	if !set("NEKO_SECRET_KEY") && !set(config.SecretKeyEnv) {
		missing = append(missing, config.SecretKeyEnv+" is not set, so a new container makes a new key and cannot read the saved settings")
	}
	if !set("OPENNEKO_FILES_BUCKET") {
		missing = append(missing, "OPENNEKO_FILES_BUCKET is not set, so user files stay on the container disk and are lost when the container stops")
	}
	if u, err := url.Parse(strings.TrimSpace(getenv("OPENNEKO_PUBLIC_URL"))); err != nil || u.Scheme != "https" || u.Host == "" {
		missing = append(missing, "OPENNEKO_PUBLIC_URL is not an https address, so chat apps and outside services cannot reach this install")
	}
	for _, m := range missing {
		fmt.Fprintf(out, "serverless: missing — %s\n", m)
	}
	if on, err := strconv.ParseBool(strings.TrimSpace(getenv("OPENNEKO_WEB_JOBS"))); err == nil && !on {
		fmt.Fprintln(out, "serverless: jobs run inside each scheduler call; give the call a time limit above the longest agent run")
	} else {
		fmt.Fprintln(out, "serverless: jobs run between requests; keep the processor on (Cloud Run: CPU always allocated) or set OPENNEKO_WEB_JOBS=false")
	}
	if runner := strings.TrimSpace(getenv(runnerlink.URLEnv)); runner == "" {
		fmt.Fprintf(out, "serverless: agent turns run beside web; set %s to use a runner service\n", runnerlink.URLEnv)
	} else if u, err := url.Parse(runner); err != nil || u.Host == "" {
		missing = append(missing, runnerlink.URLEnv+" is not an address, so agent turns fail")
		fmt.Fprintf(out, "serverless: missing — %s\n", missing[len(missing)-1])
	} else if !set(runnerlink.SecretEnv) && !set(runnerlink.SecretEnv+"_FILE") {
		missing = append(missing, runnerlink.SecretEnv+" is not set, so the runner service refuses the agent turns")
		fmt.Fprintf(out, "serverless: missing — %s\n", missing[len(missing)-1])
	} else {
		fmt.Fprintf(out, "serverless: agent turns run in the runner service at %s://%s\n", u.Scheme, u.Host)
	}
	if state, err := statestore.FromEnv(getenv); err != nil {
		fmt.Fprintf(out, "serverless: missing — %v\n", err)
		missing = append(missing, err.Error())
	} else if state.Shared {
		fmt.Fprintf(out, "serverless: the saved settings are in the database, and skills, memory and uploads are in %s\n", state.Bucket.Bucket)
	} else {
		folders := []string{config.Dir(""), webfront.OrgFoldersRoot()}
		if dir := webfront.GraphjinFolder(); dir != "" {
			folders = append(folders, dir)
		}
		fmt.Fprintf(out, "serverless: set %s=shared, or keep these folders on one shared volume, or saved settings, skills, memory and uploads are lost: %s\n", statestore.ModeEnv, strings.Join(folders, ", "))
	}
	if len(missing) == 0 {
		fmt.Fprintln(out, "serverless: ready")
	}
	return len(missing) > 0
}

// stateSyncDoctor reports the shared files that a copy of web could not
// write and passed over.
func stateSyncDoctor(ctx context.Context, out io.Writer, getenv func(string) string) {
	if state, err := statestore.FromEnv(getenv); err != nil || !state.Shared {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := defaultConn()
	if err != nil {
		return
	}
	pool, err := db.Open(ctx, conn, "openneko doctor", nil)
	if err != nil {
		fmt.Fprintf(out, "serverless: the shared files cannot be checked: %v\n", err)
		return
	}
	defer pool.Close()
	skipped, err := statestore.SkippedFiles(ctx, pool)
	if err != nil {
		fmt.Fprintf(out, "serverless: the shared files cannot be checked: %v\n", err)
		return
	}
	writeSkippedLine(out, skipped)
}

func writeSkippedLine(out io.Writer, skipped map[string]string) {
	if len(skipped) == 0 {
		fmt.Fprintln(out, "serverless: every shared file is in step")
		return
	}
	names := make([]string, 0, len(skipped))
	for name := range skipped {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) > 5 {
		names = names[:5]
	}
	fmt.Fprintf(out, "serverless: %d shared file(s) could not be written on a copy of web and were passed over, for example %s\n", len(skipped), strings.Join(names, ", "))
}
