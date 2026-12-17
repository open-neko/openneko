package webfront

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStoredQueryCut(t *testing.T) {
	var calls []string
	toolText, status := "", 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, r.URL.Path+" "+r.Header.Get("Authorization")+" "+string(body))
		if status != 200 {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("content-type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1,
			"result": map[string]any{"content": []any{map[string]any{"type": "text", "text": toolText}}}})
	}))
	t.Cleanup(srv.Close)
	header := http.Header{"Authorization": {"Bearer token-1"}}
	parse := func(raw string) any {
		v, err := jsParse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	check := func(data string) error {
		return storedQueryCut(context.Background(), srv.URL+"/api/v1/graphql", header, "{ orders { id } }", jsObjOf("since", "2026-01-01"), parse(data))
	}

	if err := check(`{"orders":[{"count_id":200}],"one":{"id":1}}`); err != nil || len(calls) != 0 {
		t.Fatalf("a result with no list of rows asks DeepORG nothing: %v, %d calls", err, len(calls))
	}

	toolText = `{"data":{"orders":[{"id":1},{"id":2}]}}`
	if err := check(`{"orders":[{"id":1},{"id":2}]}`); err != nil {
		t.Fatalf("a complete list: %v", err)
	}
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "/api/v1/mcp Bearer token-1 ") ||
		!strings.Contains(calls[0], `"name":"execute_graphql"`) || !strings.Contains(calls[0], `"since":"2026-01-01"`) {
		t.Fatalf("the check call: %v", calls)
	}

	toolText = `{"data":{"orders":[{"id":1},{"id":2}]},"truncation":{"message":"orders returned 2 rows and reached its row limit (2)"}}`
	err := check(`{"customers":[{"orders":[{"id":1},{"id":2}]}]}`)
	var cut cutListError
	if !errors.As(err, &cut) || !strings.Contains(err.Error(), "reached its row limit (2)") {
		t.Fatalf("a cut list: %v", err)
	}

	status = 500
	if err := check(`{"orders":[{"id":1},{"id":2}]}`); err == nil || errors.As(err, &cut) || !strings.Contains(err.Error(), "could not be checked") {
		t.Fatalf("a check that fails: %v", err)
	}
}
