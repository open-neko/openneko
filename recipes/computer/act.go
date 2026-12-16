package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// The acts of a bot go through agent-desktop, which reads and uses the
// accessibility tree of the browser window. The text of the page comes from
// page-text, which reads the same tree.

type node struct {
	Role     string   `json:"role"`
	Name     string   `json:"name"`
	Value    string   `json:"value"`
	Ref      string   `json:"ref_id"`
	States   []string `json:"states"`
	Children []node   `json:"children"`
}

type pageInfo struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

// agent runs one agent-desktop command and gives its data.
func (s *Server) agent(ctx context.Context, d *desktop, stdin *string, args ...string) (json.RawMessage, error) {
	var in *strings.Reader
	if stdin != nil {
		in = strings.NewReader(*stdin)
	}
	var out []byte
	var err error
	if in != nil {
		out, err = s.run(ctx, d, in, "agent-desktop", args...)
	} else {
		out, err = s.run(ctx, d, nil, "agent-desktop", args...)
	}
	var res struct {
		OK    bool            `json:"ok"`
		Data  json.RawMessage `json:"data"`
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(out, &res) != nil {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("agent-desktop %s gave no JSON", args[0])
	}
	if !res.OK {
		return nil, agentError{code: res.Error.Code, message: res.Error.Message}
	}
	return res.Data, nil
}

type agentError struct{ code, message string }

func (e agentError) Error() string { return e.code + ": " + e.message }

func (s *Server) pageText(ctx context.Context, d *desktop) (pageInfo, error) {
	var page pageInfo
	out, err := s.run(ctx, d, nil, "page-text")
	if err != nil {
		return page, err
	}
	return page, json.Unmarshal(out, &page)
}

func findRole(n *node, role string) *node {
	if n.Role == role {
		return n
	}
	for i := range n.Children {
		if found := findRole(&n.Children[i], role); found != nil {
			return found
		}
	}
	return nil
}

func shortRef(ref string) string {
	if i := strings.LastIndex(ref, ":"); i >= 0 {
		return ref[i+1:]
	}
	return ref
}

// structureRoles are the roles that hold or describe other elements. The
// text of the page already carries what they say.
var structureRoles = map[string]bool{
	"webarea": true, "cell": true, "row": true, "table": true, "statictext": true, "option": true, "group": true, "list": true,
	"listitem": true, "heading": true, "paragraph": true, "section": true, "image": true, "separator": true, "scrollarea": true,
	"toolbar": true, "landmark": true, "form": true, "article": true, "label": true, "columnheader": true, "rowheader": true,
}

// elementLines lists the elements of the page that a bot can use.
func elementLines(n *node, out *[]string) {
	if len(*out) >= 400 {
		return
	}
	hidden := false
	for _, st := range n.States {
		if st == "hidden" {
			hidden = true
		}
	}
	if n.Ref != "" && !structureRoles[n.Role] && !hidden && (n.Name != "" || n.Value != "" || n.Role == "textfield" || n.Role == "combobox") {
		line := n.Role
		if n.Name != "" {
			line += " " + jsonText(clip(n.Name, 120))
		}
		if n.Value != "" && n.Role != "passwordtext" {
			line += " value=" + jsonText(clip(n.Value, 120))
		}
		for _, st := range n.States {
			switch st {
			case "disabled", "checked", "selected", "expanded", "focused", "required", "readonly":
				line += " (" + st + ")"
			}
		}
		*out = append(*out, line+" [ref="+shortRef(n.Ref)+"]")
	}
	for i := range n.Children {
		elementLines(&n.Children[i], out)
	}
}

func jsonText(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

func clip(s string, max int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return string(r)
}

// look reads the page: its address, its title, its text and its elements.
func (s *Server) look(ctx context.Context, d *desktop) (map[string]string, error) {
	var page pageInfo
	var err error
	// A page that loads changes for a moment: read the text until two reads
	// agree, for some seconds at most. The text read is fast.
	last := ""
	for try := 0; try < 12; try++ {
		if page, err = s.pageText(ctx, d); err != nil {
			return nil, err
		}
		now := page.URL + "\x00" + page.Title + "\x00" + fmt.Sprint(len(page.Text))
		// A new page can show its text before the browser reports its address.
		if now == last && page.URL != "" && !(page.URL == "about:blank" && page.Text != "") {
			break
		}
		last = now
		time.Sleep(settleFor)
	}
	// One snapshot of a very large page takes many seconds, so a long page
	// starts at a depth that is likely to fit.
	depth := 0
	if len(page.Text) > largePageChars {
		depth = 2
	}
	var tree node
	var snapshotID string
	for {
		data, err := s.agent(ctx, d, nil, "snapshot", "--app", browser, "-i", "--compact", "--max-depth", snapshotDepths[depth], "--timeout-ms", "20000")
		var tooLarge agentError
		if asAgent(err, &tooLarge) && tooLarge.code == "TREE_TOO_LARGE" && depth < len(snapshotDepths)-1 {
			depth++
			continue
		}
		if err != nil {
			return nil, err
		}
		var snap struct {
			ID   string `json:"snapshot_id"`
			Tree node   `json:"tree"`
		}
		if err := json.Unmarshal(data, &snap); err != nil {
			return nil, err
		}
		tree, snapshotID = snap.Tree, snap.ID
		break
	}
	d.snapshot = snapshotID
	var lines []string
	if web := findRole(&tree, "webarea"); web != nil {
		elementLines(web, &lines)
	}
	elements := strings.Join(lines, "\n")
	if depth > 0 && elements != "" {
		elements += "\n(The page has more elements than this list holds. To reach another one, open its address or use the search of the page.)"
	}
	return map[string]string{"url": page.URL, "title": page.Title, "text": strings.TrimSpace(page.Text), "elements": elements}, nil
}

// snapshotDepths are the depths of the element tree to try, in order. A
// page with thousands of links is too large for one snapshot at full depth.
var snapshotDepths = []string{"40", "12", "10", "8", "6"}

const largePageChars = 25000

func (d *desktop) ref(short string) (string, error) {
	short = strings.TrimPrefix(strings.TrimSpace(short), "@")
	if d.snapshot == "" || !refPattern.MatchString(short) {
		return "", refusal("no such ref on this page; read the page again")
	}
	return "@" + d.snapshot + ":" + short, nil
}

var refPattern = keyPattern

// keys are the names that xdotool takes for the keys of a bot.
var keys = map[string]string{
	"enter": "Return", "return": "Return", "tab": "Tab", "escape": "Escape", "esc": "Escape", "backspace": "BackSpace",
	"delete": "Delete", "pagedown": "Next", "pageup": "Prior", "home": "Home", "end": "End", "space": "space",
	"up": "Up", "down": "Down", "left": "Left", "right": "Right", "arrowup": "Up", "arrowdown": "Down",
	"arrowleft": "Left", "arrowright": "Right", "back": "alt+Left", "forward": "alt+Right", "reload": "F5",
}

// press sends keys to the browser window. The keyboard works on a page of
// any size; the accessibility tree of a very large page can fail to answer.
func (s *Server) press(ctx context.Context, d *desktop, keys ...string) error {
	script := `w=$(xdotool search --onlyvisible --class firefox | tail -1); [ -n "$w" ] && xdotool windowactivate --sync "$w"; xdotool key --clearmodifiers -- "$@"`
	_, err := s.run(ctx, d, nil, "sh", append([]string{"-c", script, "sh"}, keys...)...)
	return err
}

// act is one act of a bot on the browser. Each act wakes the desktop and
// answers with the page as it is after the act.
func (s *Server) act(w http.ResponseWriter, r *http.Request, d *desktop) {
	var in struct {
		Kind, URL, Ref, Text, Key string
		Secret                    bool
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "bad act"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), actTimeout)
	defer cancel()
	if err := s.wake(ctx, d); err != nil {
		fail(w, err)
		return
	}
	err := s.doAct(ctx, d, in.Kind, in.URL, in.Ref, in.Text, in.Key)
	var agentErr agentError
	if asAgent(err, &agentErr) {
		err = refusal("the act failed (" + strings.ToLower(agentErr.code) + "); read the page again and use a ref of the new page")
	}
	if err != nil {
		fail(w, err)
		return
	}
	if in.Kind != "look" {
		time.Sleep(settleFor)
	}
	page, err := s.look(ctx, d)
	if err != nil {
		fail(w, err)
		return
	}
	d.lastUse = time.Now()
	sendJSON(w, http.StatusOK, page)
}

func asAgent(err error, target *agentError) bool {
	e, ok := err.(agentError)
	if ok {
		*target = e
	}
	return ok
}

func (s *Server) doAct(ctx context.Context, d *desktop, kind, url, ref, text, key string) error {
	wait := []string{"--timeout-ms", "20000"}
	switch kind {
	case "look":
		return nil
	case "open":
		if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") || len(url) > 2000 || strings.ContainsAny(url, "\n\r\t ") {
			return refusal("url must start with https:// or http://")
		}
		// The browser that runs takes the address and opens it in its tab.
		_, err := s.run(ctx, d, nil, browser, "--profile", desktopHome+"/.browser", url)
		return err
	case "click":
		full, err := d.ref(ref)
		if err != nil {
			return err
		}
		_, err = s.agent(ctx, d, nil, append([]string{"click", full}, wait...)...)
		return err
	case "type":
		full, err := d.ref(ref)
		if err != nil {
			return err
		}
		if len(text) > 4000 {
			return refusal("the text is too long")
		}
		if _, err := s.agent(ctx, d, nil, append([]string{"focus", full, "--headed"}, wait...)...); err != nil {
			return err
		}
		if err := s.press(ctx, d, "ctrl+a"); err != nil {
			return err
		}
		if text == "" {
			return s.press(ctx, d, "Delete")
		}
		// Some pages put another element in place of a field that gets the
		// focus, so the keys go to the element that holds the focus now.
		_, err = s.run(ctx, d, strings.NewReader(text), "xdotool", "type", "--delay", "8", "--file", "-")
		return err
	case "key":
		name, ok := keys[strings.ToLower(strings.TrimSpace(key))]
		if !ok {
			return refusal("key is one of Enter, Tab, Escape, BackSpace, Delete, PageDown, PageUp, Home, End, Space, Up, Down, Left, Right, Back, Forward, Reload")
		}
		return s.press(ctx, d, name)
	}
	return refusal("kind is one of open, look, click, type, key")
}
