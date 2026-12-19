package webfront

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-neko/neko/apps/openneko/internal/releasefeed"
)

func init() {
	releaseFetch = func(context.Context, string) ([]byte, error) {
		return nil, errors.New("tests reach no network")
	}
}

type fakeFeed struct {
	mu        sync.Mutex
	body      string
	err       error
	addresses []string
}

func (f *fakeFeed) fetch(_ context.Context, address string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.addresses = append(f.addresses, address)
	return []byte(f.body), f.err
}

func (f *fakeFeed) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.addresses)
}

func useFeed(t *testing.T, f *fakeFeed) {
	old := releaseFetch
	releaseFetch = f.fetch
	t.Cleanup(func() { releaseFetch = old })
}

func TestReleaseNoticeAdminOnly(t *testing.T) {
	f, _, _ := signinFront(t, liveScalekit)
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/v1/admin/release-notice", ""},
		{"POST", "/api/v1/admin/release-notice/dismiss", `{"version":"7.4.0"}`},
		{"POST", "/api/v1/admin/diagnosis", ""},
	} {
		if w := call(f, c.method, c.path, c.body, sessionCookie("member")); w.Code != 403 {
			t.Errorf("%s %s as a member: %d %s", c.method, c.path, w.Code, w.Body.String())
		}
		if w := call(f, c.method, c.path, c.body, nil); w.Code == 200 {
			t.Errorf("%s %s as anonymous: %d", c.method, c.path, w.Code)
		}
	}
}

func TestReleaseNoticeShowsANewerRelease(t *testing.T) {
	t.Setenv(SchedulerEnv, "external")
	t.Setenv(InstallKindEnv, "laptop")
	t.Setenv(releasefeed.URLEnv, "")
	t.Setenv(releasefeed.SwitchEnv, "")
	f, _, _ := signinFront(t, liveScalekit)
	f.API.Version = "7.3.2"
	feed := &fakeFeed{body: `{"tag_name":"v7.4.0","name":"Security release","body":"### Bug Fixes\n* **db:** add a table ([abc1234](https://x.example/c))"}`}
	useFeed(t, feed)
	admin := sessionCookie("admin")
	ctx := context.Background()
	now := time.Now()

	if got := decode(t, call(f, "GET", "/api/v1/admin/release-notice", "", admin)); got["update"] != nil || got["checkOn"] != true {
		t.Fatalf("before a check: %v", got)
	}
	f.API.CheckRelease(ctx, now)
	f.API.CheckRelease(ctx, now.Add(time.Hour))
	if feed.calls() != 1 || feed.addresses[0] != releasefeed.DefaultURL {
		t.Fatalf("the check must read the public feed once a day: %v", feed.addresses)
	}
	got := decode(t, call(f, "GET", "/api/v1/admin/release-notice", "", admin))
	update, _ := got["update"].(map[string]any)
	if update == nil || update["version"] != "7.4.0" || update["security"] != true || update["databaseChanges"] != true || got["current"] != "7.3.2" {
		t.Fatalf("notice %v", got)
	}
	if summary := update["summary"].([]any); len(summary) != 2 || summary[1] != "• Add a table" {
		t.Errorf("summary %v", summary)
	}
	steps := got["install"].(map[string]any)["steps"].([]any)
	if !strings.Contains(steps[1].(string), "openneko upgrade") {
		t.Errorf("laptop steps %v", steps)
	}

	if w := call(f, "POST", "/api/v1/admin/release-notice/dismiss", `{"version":"v7.4.0"}`, admin); w.Code != 200 {
		t.Fatalf("dismiss %d %s", w.Code, w.Body.String())
	}
	if got := decode(t, call(f, "GET", "/api/v1/admin/release-notice", "", admin)); got["update"] != nil {
		t.Fatalf("a dismissed version still shows: %v", got)
	}

	feed.body = `{"tag_name":"v7.4.1","body":""}`
	f.API.CheckRelease(ctx, now.Add(25*time.Hour))
	if got := decode(t, call(f, "GET", "/api/v1/admin/release-notice", "", admin)); got["update"].(map[string]any)["version"] != "7.4.1" {
		t.Fatalf("the next version must show again: %v", got)
	}

	feed.err = errors.New("no route out")
	f.API.CheckRelease(ctx, now.Add(50*time.Hour))
	if got := decode(t, call(f, "GET", "/api/v1/admin/release-notice", "", admin)); got["update"].(map[string]any)["version"] != "7.4.1" {
		t.Fatalf("a failed check must keep the last answer and stay silent: %v", got)
	}

	f.API.Version = "7.4.1"
	if got := decode(t, call(f, "GET", "/api/v1/admin/release-notice", "", admin)); got["update"] != nil {
		t.Fatalf("the running version is the latest: %v", got)
	}
}

func TestReleaseCheckSwitchAndFeed(t *testing.T) {
	t.Setenv(SchedulerEnv, "external")
	f, _, _ := signinFront(t, liveScalekit)
	f.API.Version = "7.3.2"
	feed := &fakeFeed{body: `{"tag_name":"v7.4.0"}`}
	useFeed(t, feed)
	t.Setenv(releasefeed.SwitchEnv, "off")
	f.API.CheckRelease(context.Background(), time.Now())
	if feed.calls() != 0 {
		t.Fatal("the check ran with the switch off")
	}
	if got := decode(t, call(f, "GET", "/api/v1/admin/release-notice", "", sessionCookie("admin"))); got["checkOn"] != false || got["update"] != nil {
		t.Fatalf("switch off: %v", got)
	}
	t.Setenv(releasefeed.SwitchEnv, "")
	t.Setenv(releasefeed.URLEnv, "https://mirror.example/feed.json")
	f.API.CheckRelease(context.Background(), time.Now())
	if feed.calls() != 1 || feed.addresses[0] != "https://mirror.example/feed.json" {
		t.Fatalf("the configured feed: %v", feed.addresses)
	}
}

func TestInstallUpdateSteps(t *testing.T) {
	for kind, want := range map[string]string{
		"docker": "v7.4.0", "gcp-marketplace": "image tag to v7.4.0", "aws-marketplace": "ImageTag to v7.4.0", "azure-marketplace": "version v7.4.0",
	} {
		steps := installUpdateSteps(kind, "7.4.0")
		joined := strings.Join(steps.Steps, " ")
		if steps.Kind != kind || !strings.Contains(joined, want) || !strings.Contains(joined, "7.4.0") {
			t.Errorf("%s: %+v", kind, steps)
		}
	}
	t.Setenv(InstallKindEnv, "aws-marketplace")
	if InstallKind() != "aws-marketplace" {
		t.Error("the install kind must follow the setting")
	}
	t.Setenv(InstallKindEnv, "")
	t.Setenv("OPENNEKO_IN_CONTAINER", "false")
	if InstallKind() != "laptop" {
		t.Error("a native install is a laptop install")
	}
}
