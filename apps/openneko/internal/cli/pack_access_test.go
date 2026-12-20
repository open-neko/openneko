package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPackAccessCommands(t *testing.T) {
	var bodies []map[string]any
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/admin/packs/call-desk/access" {
			t.Fatalf("path %s", r.URL.Path)
		}
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"service":{"label":"Call desk","rights":["runWorkflows","actForPeople"]},"keys":[{"id":"k1","name":"Bridge","rights":["runWorkflows"],"people":["member"],"expiresAt":null}]}`)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		_, _ = io.WriteString(w, `{"key":{"id":"k1","name":"Bridge"},"token":"onk_pak_fixture","endpoint":"https://neko.example/api/v1/mcp"}`)
	})
	out, err := runPackCommand(t, handler, "access", "list", "call-desk")
	if err != nil || !strings.Contains(out, "Call desk may ask for: runWorkflows, actForPeople") || !strings.Contains(out, "k1  Bridge  runWorkflows; 1 people; no end date") {
		t.Fatalf("list: %s %v", out, err)
	}
	out, err = runPackCommand(t, handler, "access", "create", "call-desk", "--name", "Bridge", "--right", "runWorkflows", "--person", "m@example.com", "--expires", "2027-01-31")
	if err != nil || !strings.Contains(out, "Copy the key now. OpenNeko shows it only once.") || !strings.Contains(out, "onk_pak_fixture") {
		t.Fatalf("create: %s %v", out, err)
	}
	if _, err := runPackCommand(t, handler, "access", "revoke", "call-desk", "k1"); err != nil {
		t.Fatal(err)
	}
	if _, err := runPackCommand(t, handler, "access", "people", "call-desk", "k1", "--person", "o@example.com"); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(bodies)
	want := `[{"expiresAt":"2027-01-31","name":"Bridge","op":"create","people":["m@example.com"],"rights":["runWorkflows"]},{"keyId":"k1","op":"revoke"},{"keyId":"k1","op":"people","people":["o@example.com"]}]`
	if string(got) != want {
		t.Fatalf("bodies %s", got)
	}
}
