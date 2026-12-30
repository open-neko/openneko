package webfront

import "testing"

func TestVoiceSettings(t *testing.T) {
	f, _ := settingsFront(t)
	admin, member := sessionCookie("admin"), sessionCookie("member")
	path := "/api/v1/settings/voice"
	expect := func(who map[string]string, method, body string, code int, out string) {
		t.Helper()
		if w := call(f, method, path, body, who); w.Code != code || w.Body.String() != out {
			t.Errorf("%s %s: %d %s", method, body, w.Code, w.Body)
		}
	}
	expect(member, "GET", "", 200, `{"autoSend":true,"language":null}`)
	expect(member, "PUT", `{"language":"ar"}`, 200, `{"autoSend":true,"language":"ar"}`)
	expect(member, "PUT", `{"autoSend":false}`, 200, `{"autoSend":false,"language":"ar"}`)
	expect(member, "PUT", `{"language":"en"}`, 200, `{"autoSend":false,"language":"en"}`)
	expect(member, "GET", "", 200, `{"autoSend":false,"language":"en"}`)
	expect(admin, "GET", "", 200, `{"autoSend":true,"language":null}`)
	expect(member, "PUT", `{"language":"fr","autoSend":true}`, 400, `{"error":"language must be en or ar"}`)
	expect(member, "PUT", `{"autoSend":"yes"}`, 400, `{"error":"autoSend must be true or false"}`)
	expect(member, "PUT", `null`, 400, `{"error":"send a language or autoSend"}`)
	expect(member, "GET", "", 200, `{"autoSend":false,"language":"en"}`)
}
