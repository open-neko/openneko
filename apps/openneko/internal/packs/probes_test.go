package packs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProbeSQLAcceptsOnlyOneSelect(t *testing.T) {
	limits := ProbeLimits{Tables: []string{"core_config_data", "store", "customer_entity"}, BlockedTables: []string{"admin_user"},
		BlockedColumns: []string{"customer_entity.password_hash", "secret"}}
	for statement, ok := range map[string]bool{
		"SELECT path, value FROM {table:core_config_data} WHERE scope = 'default'":                                          true,
		" select store_id from {table:store} where code = ?":                                                                true,
		"SELECT store_id AS storeId, COALESCE(code, '') AS code FROM {table:store} WHERE ((? = 'all' AND code <> 'admin'))": true,
		"SELECT COUNT(*) AS n FROM `store`":                                                                                 false,
		"SELECT COUNT(*) AS n FROM {table:store} LIMIT 1":                                                                   true,
		"UPDATE {table:store} SET name = 'x'":                                                                               false,
		"SELECT 1; DROP TABLE {table:store}":                                                                                false,
		"SELECT * INTO OUTFILE '/tmp/x' FROM {table:store}":                                                                 false,
		"SELECT * FROM {table:store}":                                                                                       false,
		"SELECT code FROM {table:store} FOR UPDATE":                                                                         false,
		"SELECT SLEEP(100) FROM {table:store}":                                                                              false,
		"SELECT GET_LOCK('x', 10) AS l FROM {table:store}":                                                                  false,
		"SELECT code FROM {table:store-x}":                                                                                  false,
		"WITH x AS (SELECT 1) DELETE FROM store":                                                                            false,
		"SELECT 'currency/options/base' AS path, password_hash AS value FROM {table:customer_entity}":                       false,
		"SELECT secret FROM {table:store}":                                                                                  false,
		"SELECT user FROM {table:admin_user}":                                                                               false,
		"SELECT code FROM {table:sales_order}":                                                                              false,
		"SELECT code FROM {table:store}, mysql.user":                                                                        false,
		"SELECT code FROM {table:store} JOIN {table:customer_entity} ON 1 = 1":                                              false,
		"SELECT (SELECT email FROM {table:customer_entity} LIMIT 1) AS code FROM {table:store}":                             false,
		"SELECT code FROM {table:store} WHERE code = 'a' -- x":                                                              false,
		"SELECT @@version AS v FROM {table:store}":                                                                          false,
		"SELECT code FROM {table:store} WHERE code = 'a\\' OR 1=1":                                                          false,
	} {
		if err := CheckProbeStatement(statement, limits); (err == nil) != ok {
			t.Errorf("%q: %v", statement, err)
		}
	}
	got, err := ProbeTables("SELECT * FROM {table:store}", "m2_")
	if err != nil || got != "SELECT * FROM `m2_store`" {
		t.Errorf("tables: %q %v", got, err)
	}
	if _, err := ProbeTables("SELECT * FROM {table:store}", "m2-"); err == nil {
		t.Error("a prefix with a dash is refused")
	}
}

func TestProbeReadsOnlyTablesTheSourceAllows(t *testing.T) {
	root := filepath.Join(t.TempDir(), "magento")
	if err := os.CopyFS(root, os.DirFS(repoPath("packs", "magento"))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "graphjin", "sources.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(raw), "      probe_tables:\n        - core_config_data\n", "", 1)
	if text == string(raw) {
		t.Fatal("the source declares no probe tables")
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBundle(root); err == nil || !strings.Contains(err.Error(), "reads core_config_data, which the source does not allow") {
		t.Fatalf("a probe read a table outside the allowlist: %v", err)
	}
}
