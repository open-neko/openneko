package main

import (
	"strings"
	"testing"
)

func TestWorkspacePath(t *testing.T) {
	for in, want := range map[string]string{
		"trackers/orders.md": "workspace/trackers/orders.md",
		"../../etc/passwd":   "workspace/etc/passwd",
		"/a//b":              "workspace/a/b",
	} {
		if got, ok := workspacePath(in); !ok || got != want {
			t.Errorf("workspacePath(%q) = %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "/", "..", "a\x00b"} {
		if got, ok := workspacePath(in); ok {
			t.Errorf("workspacePath(%q) passed as %q", in, got)
		}
	}
}

func TestElementLines(t *testing.T) {
	web := node{Role: "webarea", Ref: "@s1:e1", Children: []node{
		{Role: "paragraph"},
		{Role: "textfield", Name: "Email", Value: "amy@shop.example", Ref: "@s1:e2", States: []string{"focused"}},
		{Role: "passwordtext", Name: "Password", Value: "hunter2", Ref: "@s1:e3"},
		{Role: "button", Name: "Sign in", Ref: "@s1:e4"},
		{Role: "menu", Name: "Hidden", Ref: "@s1:e5", States: []string{"hidden"}},
		{Role: "group", Ref: "@s1:e6"},
		{Role: "cell", Name: "About Us", Ref: "@s1:e7", Children: []node{{Role: "link", Name: "About Us", Ref: "@s1:e8"}}},
	}}
	var lines []string
	elementLines(&web, &lines)
	got := strings.Join(lines, "\n")
	want := `textfield "Email" value="amy@shop.example" (focused) [ref=e2]
passwordtext "Password" [ref=e3]
button "Sign in" [ref=e4]
link "About Us" [ref=e8]`
	if got != want {
		t.Fatalf("lines:\n%s\nwant:\n%s", got, want)
	}
}

func TestRef(t *testing.T) {
	d := &desktop{}
	if _, err := d.ref("e2"); err == nil {
		t.Fatal("a ref passed with no page read")
	}
	d.snapshot = "s9"
	if got, err := d.ref("@e2"); err != nil || got != "@s9:e2" {
		t.Fatalf("ref: %q %v", got, err)
	}
	if _, err := d.ref("e2; rm -rf /"); err == nil {
		t.Fatal("a ref with other characters passed")
	}
}

func TestDesktopLimits(t *testing.T) {
	s := &Server{Name: "openneko-desktop", Image: "img", Memory: "1g", CPUs: "1"}
	d := &desktop{name: "openneko-desktop-abc"}
	for name, args := range map[string][]string{"desktop": s.desktopArgs(d), "files": s.fileArgs(d, true, "cat")} {
		line := " " + strings.Join(args, " ") + " "
		for _, want := range []string{" --cap-drop ALL ", " --security-opt no-new-privileges ", " --user 1000:1000 ", " --read-only ", " --memory ", " -v openneko-desktop-abc:/home/desktop "} {
			if !strings.Contains(line, want) {
				t.Errorf("%s: missing %q in %q", name, want, line)
			}
		}
		for _, bad := range []string{"docker.sock", "--privileged", "--cap-add", "--network host", "OPENNEKO_COMPUTER_KEY"} {
			if strings.Contains(line, bad) {
				t.Errorf("%s: %q in %q", name, bad, line)
			}
		}
	}
	if line := strings.Join(s.fileArgs(d, false, "cat"), " "); !strings.Contains(line, "--network none") {
		t.Errorf("file work has a network: %q", line)
	}
	if line := strings.Join(s.limitArgs(d), " "); !strings.Contains(line, "--network container:openneko-desktop-abc") || strings.Contains(line, " -v ") {
		t.Errorf("limit: %q", line)
	}
}
