package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestSchedulerDoctor(t *testing.T) {
	none := func(string) string { return "" }
	var out bytes.Buffer
	t.Setenv("OPENNEKO_SCHEDULER", "")
	if schedulerDoctor(&out, none) || strings.Count(out.String(), "\n") != 1 || !strings.Contains(out.String(), "inside OpenNeko") {
		t.Fatalf("default doctor = %q", out.String())
	}

	t.Setenv("OPENNEKO_SCHEDULER", "external")
	out.Reset()
	if !schedulerDoctor(&out, none) {
		t.Fatalf("an empty serverless install passed: %q", out.String())
	}
	for _, name := range []string{"OPENNEKO_JOBS_WAKE_TOKEN", "NEKO_SECRET_KEY", "OPENNEKO_FILES_BUCKET", "OPENNEKO_PUBLIC_URL", "shared volume"} {
		if !strings.Contains(out.String(), name) {
			t.Errorf("the report names no %s: %q", name, out.String())
		}
	}

	env := map[string]string{"OPENNEKO_JOBS_WAKE_TOKEN": "x", "OPENNEKO_DATABASE_URL": "postgres://db/neko", "NEKO_SECRET_KEY": "k",
		"OPENNEKO_FILES_BUCKET": "s3://files", "OPENNEKO_PUBLIC_URL": "https://neko.example.com", "OPENNEKO_WEB_JOBS": "false"}
	out.Reset()
	if schedulerDoctor(&out, func(name string) string { return env[name] }) || !strings.Contains(out.String(), "serverless: ready") {
		t.Fatalf("a complete serverless install failed: %q", out.String())
	}
	if strings.Contains(out.String(), "postgres://") {
		t.Fatal("the report prints the database address")
	}
	if !strings.Contains(out.String(), "agent turns run beside web") {
		t.Errorf("the report names no runner mode: %q", out.String())
	}

	env["OPENNEKO_RUNNER_URL"] = "https://user:pw@runner.internal/path"
	out.Reset()
	if !schedulerDoctor(&out, func(name string) string { return env[name] }) || !strings.Contains(out.String(), "OPENNEKO_RUNNER_SECRET is not set") {
		t.Fatalf("a runner service with no secret passed: %q", out.String())
	}
	env["OPENNEKO_RUNNER_SECRET"] = "s"
	out.Reset()
	if schedulerDoctor(&out, func(name string) string { return env[name] }) || !strings.Contains(out.String(), "agent turns run in the runner service at https://runner.internal\n") {
		t.Fatalf("a runner service failed: %q", out.String())
	}
	if strings.Contains(out.String(), "pw") {
		t.Fatal("the report prints the runner login")
	}
}

func TestDoctorCountsTheSharedFilesPassedOver(t *testing.T) {
	var out bytes.Buffer
	writeSkippedLine(&out, map[string]string{"agents/org/a.md": "x", "deeporg/b.yml": "y"})
	if !strings.Contains(out.String(), "2 shared file(s)") || !strings.Contains(out.String(), "agents/org/a.md") {
		t.Fatalf("got %q", out.String())
	}
}
