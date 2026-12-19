package packs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChangesetWritesOnlyToAPISources(t *testing.T) {
	root := filepath.Join(t.TempDir(), "magento")
	if err := os.CopyFS(root, os.DirFS(repoPath("packs", "magento"))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "actions", "manage_catalog.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(raw), "source: magento_operator", "source: magento_analytics", 1)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBundle(root); err == nil || !strings.Contains(err.Error(), "which is not an API source") {
		t.Fatalf("a changeset on a database source loaded: %v", err)
	}
}

func TestAutomaticChangesNeedDeclaredLimits(t *testing.T) {
	got := EvaluateCaps(&Controls{}, CapsInput{RiskClass: 2, AutoExecution: true})
	if got.Allowed || len(got.Violations) != 1 || got.Violations[0] != "This pack declares no limits for automatic changes" {
		t.Fatalf("got %+v", got)
	}
}
