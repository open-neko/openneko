package packs

import "testing"

func TestProbeSQLAcceptsOnlyOneSelect(t *testing.T) {
	for statement, ok := range map[string]bool{
		"SELECT path, value FROM {table:core_config_data} WHERE scope = 'default'": true,
		" select store_id from {table:store} where code = ?":                       true,
		"UPDATE {table:store} SET name = 'x'":                                      false,
		"SELECT 1; DROP TABLE {table:store}":                                       false,
		"SELECT * INTO OUTFILE '/tmp/x' FROM {table:store}":                        false,
		"SELECT * FROM {table:store} FOR UPDATE":                                   false,
		"SELECT SLEEP(100)":                                                        false,
		"SELECT * FROM {table:store-x}":                                            false,
		"WITH x AS (SELECT 1) DELETE FROM store":                                   false,
	} {
		if err := CheckProbeSQL(statement); (err == nil) != ok {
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
