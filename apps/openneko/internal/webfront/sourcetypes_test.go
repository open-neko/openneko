package webfront

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/open-neko/neko/apps/openneko/internal/gjhost"
	"github.com/open-neko/neko/apps/openneko/internal/sourcecheck"
)

func testSnowflakeKey(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func registeredSource(t *testing.T, payload string, secrets map[string]string) (string, error) {
	t.Helper()
	parsed, err := jsParse([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	update, err := buildGraphjinConfigUpdate(parsed.(*jsObj), func(ref string) (string, error) { return secrets[ref], nil }, configUpdateOptions{})
	if err != nil {
		return "", err
	}
	merged, err := mergeGraphjinConfigUpdate([]byte("sources: []\n"), update)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := encodeYAML(merged)
	if err != nil {
		t.Fatal(err)
	}
	return doc, nil
}

func TestRegisterSourceWritesEachDatabaseTypeAsDeepORGReadsIt(t *testing.T) {
	key := testSnowflakeKey(t)
	secrets := map[string]string{"pw": "p@ss:w/rd", "key": key}
	base := `"action":"register_source","kind":"database","name":"src","dbname":"SALES","user":"NEKO","secretRef":"pw"`
	cases := []struct {
		typ, extra string
		want       []string
		wantNot    []string
	}{
		{"postgres", `"host":"db.internal"`, []string{"host: db.internal", "password: p@ss:w/rd"}, []string{"connection_string"}},
		{"mssql", `"host":"db.internal","port":1433,"encrypt":true,"trustServerCertificate":true`,
			[]string{"type: mssql", "encrypt: true", "trust_server_certificate: true"}, nil},
		{"oracle", `"host":"db.internal"`, []string{"type: oracle"}, nil},
		{"clickhouse", `"host":"db.internal","enableTls":true`, []string{"enable_tls: true"}, nil},
		{"mongodb", `"host":"db.internal"`, []string{"type: mongodb"}, []string{"enable_tls"}},
		{"cassandra", `"host":"db.internal","port":9142,"enableTls":true`, []string{"port: 9142", "enable_tls: true"}, nil},
		{"redshift", `"host":"rs.example.com"`, []string{"connection_string: redshift://rs.example.com:5439/SALES", "password: p@ss:w/rd"}, nil},
		{"databricks", `"host":"dbc-1.cloud.databricks.com","warehouse":"abc123","schema":"default"`,
			[]string{"connection_string: databricks://dbc-1.cloud.databricks.com/abc123?catalog=SALES&schema=default", "password: p@ss:w/rd"}, nil},
		{"snowflake", `"host":"acme-xy123.snowflakecomputing.com","schema":"PUBLIC","warehouse":"WH","role":"READER"`,
			[]string{"connection_string: NEKO:p%40ss%3Aw%2Frd@acme-xy123/SALES/PUBLIC?role=READER&warehouse=WH"}, []string{"private_key_pem", "password:"}},
		{"snowflake", `"host":"acme-xy123.snowflakecomputing.com","schema":"PUBLIC","warehouse":"WH","auth":"key_pair","secretRef":"key"`,
			[]string{"connection_string: NEKO@acme-xy123/SALES/PUBLIC?warehouse=WH", "private_key_pem: |", "BEGIN PRIVATE KEY"}, []string{"password:", "key_passphrase"}},
	}
	for _, c := range cases {
		payload := "{" + base + `,"type":"` + c.typ + `",` + c.extra + "}"
		if strings.Count(payload, `"secretRef"`) == 2 {
			payload = strings.Replace(payload, `,"secretRef":"pw"`, "", 1)
		}
		doc, err := registeredSource(t, payload, secrets)
		if err != nil {
			t.Fatalf("%s: %v", c.typ, err)
		}
		for _, want := range c.want {
			if !strings.Contains(doc, want) {
				t.Errorf("%s: the document has no %q:\n%s", c.typ, want, doc)
			}
		}
		for _, not := range c.wantNot {
			if strings.Contains(doc, not) {
				t.Errorf("%s: the document holds %q:\n%s", c.typ, not, doc)
			}
		}
		if !strings.Contains(doc, "read_only: true") {
			t.Errorf("%s: the source is not read-only", c.typ)
		}
		if err := gjhost.CheckStored(doc, "c2VjcmV0LXNlY3JldC1zZWNyZXQtc2VjcmV0LXNlY3JldA==", t.TempDir()); err != nil {
			t.Errorf("%s: DeepORG refuses the document: %v\n%s", c.typ, err, doc)
		}
	}
	if len(cases) < len(sourcecheck.Types)-2 {
		t.Fatalf("the cases cover %d of %d types", len(cases), len(sourcecheck.Types))
	}
}

func TestRegisterSourceRefusesWhatDeepORGCannotReach(t *testing.T) {
	secrets := map[string]string{"pw": "pw", "notkey": "not a key"}
	base := `{"action":"register_source","kind":"database","name":"src","dbname":"SALES","user":"NEKO","secretRef":"pw",`
	for name, c := range map[string]struct{ payload, want string }{
		"snowflake host":      {base + `"type":"snowflake","host":"db.internal"}`, "Snowflake account host"},
		"snowflake bad key":   {strings.Replace(base, `"pw"`, `"notkey"`, 1) + `"type":"snowflake","host":"a.snowflakecomputing.com","auth":"key_pair"}`, "PEM"},
		"snowflake injection": {base + `"type":"snowflake","host":"a.snowflakecomputing.com","warehouse":"WH&account=evil"}`, "must hold only"},
		"databricks":          {base + `"type":"databricks","host":"dbc-1.cloud.databricks.com"}`, "warehouse"},
		"unknown type":        {base + `"type":"sqlite","host":"x"}`, ""},
		"no secret":           {strings.Replace(base, `"secretRef":"pw",`, "", 1) + `"type":"oracle","host":"x"}`, "password"},
	} {
		_, err := registeredSource(t, c.payload, secrets)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error with %q", name, err, c.want)
		}
	}
}
