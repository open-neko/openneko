package diagreport

import (
	"regexp"
	"strings"
	"testing"
)

var planted = []string{
	"sk-proj-FAKEfakeFAKEfake1234567890",
	"AKIAFAKEFAKEFAKEFAKE",
	"ghp_FAKEfakeFAKEfakeFAKEfake12",
	"xoxb-1234-FAKE-fakefakefake",
	"AIzaFAKEfakeFAKEfakeFAKEfake123",
	"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJmYWtlIn0.c2lnbmF0dXJlZmFrZQ",
	"hunter2-fake-pass",
	"s3cr3t-db-pass",
	"jane.doe@acme-fake.example",
	"ops+alerts@corp-fake.example",
	"db.acme-fake.internal",
	"erp.acme-fake.example",
	"10.20.30.40",
	"Please refund order 5512 for my aunt",
	"Rivera Logistics",
	"4111 1111 1111 1111",
	"MIIEvQIBADANBgkqhkiG9w0BAQEFAASC",
	"amitfake",
	"9f8e7d6c5b4a39281706f5e4d3c2b1a0ffeeddccbbaa",
}

var inputs = []struct{ field, value string }{
	{"recent error", "dial postgres://neko:s3cr3t-db-pass@db.acme-fake.internal:5432/erp?sslmode=require: connection refused"},
	{"recent error", "provider said 401: invalid api key sk-proj-FAKEfakeFAKEfake1234567890"},
	{"recent error", "aws login AKIAFAKEFAKEFAKEFAKE failed; GITHUB_TOKEN=ghp_FAKEfakeFAKEfakeFAKEfake12"},
	{"recent error", "slack token xoxb-1234-FAKE-fakefakefake was revoked"},
	{"recent error", "gemini key AIzaFAKEfakeFAKEfakeFAKEfake123 is not valid"},
	{"recent error", "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJmYWtlIn0.c2lnbmF0dXJlZmFrZQ"},
	{"recent error", "password=hunter2-fake-pass host=db.acme-fake.internal"},
	{"recent error", "mail to jane.doe@acme-fake.example bounced; copy to ops+alerts@corp-fake.example"},
	{"recent error", `agent turn failed on message "Please refund order 5512 for my aunt"`},
	{"recent error", `row {"customer":"Rivera Logistics","card":"4111 1111 1111 1111"} did not fit`},
	{"recent error", "key -----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASC\n-----END PRIVATE KEY----- unreadable"},
	{"recent error", "open /Users/amitfake/Library/openneko/secrets.json: permission denied"},
	{"recent error", "GET https://erp.acme-fake.example/api/orders?customer=Rivera failed"},
	{"recent error", "connect 10.20.30.40:5432 timed out"},
	{"recent error", "digest 9f8e7d6c5b4a39281706f5e4d3c2b1a0ffeeddccbbaa mismatch"},
	{"doctor", "database: FAIL — db.acme-fake.internal does not answer"},
	{"chat", "Please refund order 5512 for my aunt"},
	{"person", "Jane Doe"},
}

func TestReportHoldsNoPlantedSecret(t *testing.T) {
	rep := New()
	for _, in := range inputs {
		rep.Add("Problems", in.field, in.value)
	}
	text := rep.Text()
	for _, p := range planted {
		if strings.Contains(text, p) {
			t.Errorf("the report holds %q:\n%s", p, text)
		}
	}
	for _, p := range []string{"Jane Doe", "@", "://neko", "Rivera", "5512"} {
		if strings.Contains(strings.SplitN(text, "\n==", 2)[1], p) {
			t.Errorf("the report holds %q:\n%s", p, text)
		}
	}
	if !strings.Contains(text, "2 line(s) left out") {
		t.Errorf("the lines off the allowlist must be counted:\n%s", text)
	}
}

func TestSameHostSameCode(t *testing.T) {
	rep := New()
	rep.Add("Problems", "data", "password=x host=db.acme-fake.internal")
	rep.Add("Problems", "doctor", "database: FAIL — db.acme-fake.internal does not answer")
	codes := regexp.MustCompile(`host-[0-9a-f]{6}`).FindAllString(strings.TrimPrefix(rep.Text(), Header), -1)
	if len(codes) != 2 || codes[0] != codes[1] {
		t.Fatalf("one host must have one code, got %v", codes)
	}
	if rep.Redactor().HostCode("db.acme-fake.internal") == New().Redactor().HostCode("db.acme-fake.internal") {
		t.Fatal("two reports must give a host different codes")
	}
}

func TestSaltMatchesParts(t *testing.T) {
	salt := []byte("0123456789abcdef")
	web, cli := NewSalt(salt), NewSalt(salt)
	web.Add("Roles", "data", "DeepORG at https://erp.acme-fake.example did not answer")
	cli.Merge(web.Sections())
	cli.Add("Doctor", "doctor", "erp.acme-fake.example: unreachable")
	codes := regexp.MustCompile(`host-[0-9a-f]{6}`).FindAllString(strings.TrimPrefix(cli.Text(), Header), -1)
	if len(codes) != 2 || codes[0] != codes[1] {
		t.Fatalf("the parts must share host codes, got %v", codes)
	}
}

func TestCleanKeepsPlainFacts(t *testing.T) {
	r := NewRedactor()
	for in, want := range map[string]string{
		"7.3.2":                                 "7.3.2",
		"darwin":                                "darwin",
		"0183_pack_service_key.sql":             "0183_pack_service_key.sql",
		"ok, last success 2026-12-19T10:00:00Z": "ok, last success 2026-12-19T10:00:00Z",
		"http://127.0.0.1:3000/health":          "http://127.0.0.1:3000",
	} {
		if got := r.Clean(Fact, in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
	if got := r.Clean(Text, "it doesn't start because the socket isn't there"); got != "it doesn't start because the socket isn't there" {
		t.Errorf("apostrophes must stay: %q", got)
	}
	if got := r.Clean(Text, strings.Repeat("a ", 400)); len([]rune(got)) > textLimit {
		t.Errorf("a text line must be cut, got %d runes", len([]rune(got)))
	}
}

func TestCleanHidesEveryKnownSecretShape(t *testing.T) {
	r := NewRedactor()
	for in, secret := range map[string]string{
		"key onk_pak_0123456789ab_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcdefg failed": "onk_pak_",
		"door token onk_dev_a1b2c3d4e5f6_SECRETsecret refused":                        "onk_dev_",
		"telegram 123456789:AAHfakeFAKEfakeFAKEfakeFAKEfake123 refused":               "AAHfake",
		"slack xapp-1-A0FAKE-1234-fakefake refused":                                   "xapp-1",
		"slack xoxe-1-FAKEfake refused":                                               "xoxe-1",
		"open neko:s3cr3t@tcp(db.acme-fake.internal:3306)/erp failed":                 "s3cr3t",
		"login user=jane dbname=payroll host=db failed":                               "payroll",
		"connect [2001:db8:0:0:0:0:0:42]:5432 failed":                                 "2001:db8",
		"connect fe80::1ff:fe23:4567:890a failed":                                     "fe80::",
		"digest abcdefabcdefabcdefabcdefabcd mismatch":                                "abcdefabcdef",
		"token ABCDEFGHIJKLMNOPQRSTUVWXYZab mismatch":                                 "ABCDEFGHIJ",
	} {
		if got := r.Clean(Text, in); strings.Contains(got, secret) {
			t.Errorf("Clean(%q) = %q", in, got)
		}
	}
	for in, want := range map[string]string{
		"last migration 0186_pack_service_key_install.sql": "last migration 0186_pack_service_key_install.sql",
		"socket /var/lib/openneko/state/runner.sock":       "socket /var/lib/openneko/state/runner.sock",
		"ok, last success 2026-12-19T10:00:00Z":            "ok, last success 2026-12-19T10:00:00Z",
		"listen [::1]:4100":                                "listen [::1]:4100",
	} {
		if got := r.Clean(Fact, in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestErrorLinesKeepOnlySafeForms(t *testing.T) {
	rep := New()
	for _, label := range []string{"workflow_run_fire", "bot_turn", "magento"} {
		rep.Redactor().AllowLabel(label)
	}
	rep.Add("Jobs", "recent error", "workflow_run_fire: dial tcp 10.20.30.40:5432: connect: connection refused")
	rep.Add("Jobs", "recent error", "workflow_run_fire: customer Rivera Logistics has no account")
	rep.Add("Jobs", "recent error", "workflow_run_fire: customer Ana Silva has no account")
	rep.Add("Jobs", "recent error", "bot_turn: context deadline exceeded")
	rep.Add("Packs", "pack health", "magento: the shop of Rivera Logistics answered 401")
	text := strings.SplitN(rep.Text(), "\n==", 2)[1]
	for _, p := range []string{"Rivera", "Ana Silva", "10.20.30.40"} {
		if strings.Contains(text, p) {
			t.Errorf("the report holds %q:\n%s", p, text)
		}
	}
	for _, want := range []string{
		"recent error: workflow_run_fire: network error: dial tcp host-",
		"recent error: workflow_run_fire: other error: (error text removed) (2 times)",
		"recent error: bot_turn: timeout error: context deadline exceeded",
		"pack health: magento: sign-in error: (error text removed)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the report lacks %q:\n%s", want, text)
		}
	}
}

func TestErrorLinesDropCustomerWordsAndUnknownLabels(t *testing.T) {
	rep := New()
	rep.Redactor().AllowLabel("work_run")
	rep.Add("Jobs", "recent error", "work_run: the payroll_salaries table is missing")
	rep.Add("Jobs", "recent error", "payroll_salaries: context deadline exceeded")
	rep.Add("Jobs", "recent error", "work_run: the ana silva notes cannot be read")
	text := strings.SplitN(rep.Text(), "\n==", 2)[1]
	for _, p := range []string{"payroll", "ana", "silva", "notes"} {
		if strings.Contains(text, p) {
			t.Errorf("the report holds %q:\n%s", p, text)
		}
	}
	for _, want := range []string{
		"recent error: work_run: other error: (a table) is missing",
		"recent error: timeout error: context deadline exceeded",
		"recent error: work_run: other error: (a part) cannot be read",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the report lacks %q:\n%s", want, text)
		}
	}
	again := New()
	again.Merge(rep.Sections())
	if got := strings.SplitN(again.Text(), "\n==", 2)[1]; got != text {
		t.Errorf("a merge changed the lines:\n%s\nwant\n%s", got, text)
	}
}
