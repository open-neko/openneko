package gjhost

import (
	"strings"
	"testing"
	"time"
)

func TestAFailedLoadCarriesItsCause(t *testing.T) {
	out := &tail{}
	out.add("13:16:59 ERR > GraphJin " + LoadFailedLine + "openapi load: read specs dir \"/x\": no such file")
	out.add("13:16:59 ERR > Server starting without query engine")
	out.add("error: " + ErrNoQueryEngine.Error())
	got := out.last(time.Now())
	if !strings.HasSuffix(got, ErrNoQueryEngine.Error()+": openapi load: read specs dir \"/x\": no such file") {
		t.Fatal(got)
	}
	other := &tail{}
	other.add("GraphJin " + LoadFailedLine + "old cause")
	other.add("error: listen: address in use")
	if got := other.last(time.Now()); got != "error: listen: address in use" {
		t.Fatal(got)
	}
}
