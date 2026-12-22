package webfront

import "testing"

func TestJSValueHelpers(t *testing.T) {
	for in, want := range map[string]string{
		"ok":           "ok",
		"a\xe2\x82b":   "a\ufffdb",
		"a\xff\xfeb":   "a\ufffd\ufffdb",
		"\xf0\x9f\x98": "\ufffd",
		"\xed\xa0\x80": "\ufffd\ufffd\ufffd",
	} {
		if got := utf8Text([]byte(in)); got != want {
			t.Errorf("decode %q: %q", in, got)
		}
	}
	for in, want := range map[float64]string{4: "4.00", 0.125: "0.13", 1.005: "1.00", 2.675: "2.67", 0.5: "0.50", 1234.5678: "1234.57"} {
		if got := jsToFixed2(in); got != want {
			t.Errorf("toFixed %v: %s", in, got)
		}
	}
	v, err := jsParse([]byte(`{"b":1,"10":2,"a":{"y":-0,"x":1e400},"2":[0.1,1e-7],"b":3,"01":4}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := jsStringify(v, false); got != `{"2":[0.1,1e-7],"10":2,"b":3,"a":{"y":0,"x":null},"01":4}` {
		t.Errorf("stringify: %s", got)
	}
	if got := jsCanonical(v); got != `{"01":4,"10":2,"2":[0.1,1e-7],"a":{"x":null,"y":0},"b":3}` {
		t.Errorf("canonical: %s", got)
	}
	if got := groupThousands(1000); got != "1,000" {
		t.Errorf("group: %s", got)
	}
}
