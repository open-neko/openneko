package packs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func serviceManifest(t *testing.T, service any) (*Manifest, error) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "service-door", "pack.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	v, err := ParseYAML(raw)
	if err != nil {
		t.Fatal(err)
	}
	if service == nil {
		delete(v.(map[string]any), "service")
	} else {
		v.(map[string]any)["service"] = service
	}
	return ParseManifest(v)
}

func TestManifestService(t *testing.T) {
	m, err := serviceManifest(t, nil)
	if err != nil || m.Service != nil {
		t.Fatalf("no service: %v %v", m, err)
	}
	if _, has := m.Normalized()["service"]; has {
		t.Fatal("the normalized manifest gained a service")
	}
	if b, err := LoadBundle(filepath.Join("testdata", "service-door")); err != nil || b.Manifest.Service == nil {
		t.Fatalf("fixture bundle: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join("testdata", "service-door", "pack.yaml"))
	v, _ := ParseYAML(raw)
	m, err = ParseManifest(v)
	if err != nil || m.Service == nil || m.Service.Label != "Call desk" || !slices.Equal(m.Service.Access, ServiceRights) || !slices.Equal(m.Service.Events, []string{"call.ended"}) {
		t.Fatalf("fixture service: %+v %v", m.Service, err)
	}
	for _, c := range []struct {
		service any
		want    string
	}{
		{map[string]any{"access": []any{}}, "service.access: too small"},
		{map[string]any{"access": []any{"admin"}}, "service.access[0]: is not a right that a service can have. Use one of runWorkflows, postMessages, actForPeople, sendEvents"},
		{map[string]any{"access": []any{"runWorkflows", "runWorkflows"}}, "service.access[1]: names runWorkflows twice"},
		{map[string]any{"access": []any{"sendEvents"}}, "service.events: list the events that the service sends, because access holds sendEvents"},
		{map[string]any{"access": []any{"runWorkflows"}, "events": []any{"call.ended"}}, "service.access: add sendEvents, because the pack lists events"},
		{map[string]any{"access": []any{"sendEvents"}, "events": []any{"Call Ended"}}, "service.events[0]: must be a lowercase event name, such as call.ended"},
		{map[string]any{"access": []any{"sendEvents"}, "events": []any{"call.ended", "call.ended"}}, "service.events[1]: names call.ended twice"},
		{map[string]any{"access": []any{"runWorkflows"}, "scopes": []any{"all"}}, "service"},
	} {
		if _, err := serviceManifest(t, c.service); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v", c.service, err)
		}
	}
}
