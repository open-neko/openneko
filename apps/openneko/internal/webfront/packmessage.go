package webfront

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

type bodyCheck struct {
	Check         string          `json:"check"`
	Fields        []string        `json:"fields"`
	Field         string          `json:"field"`
	BlockTypes    []string        `json:"blockTypes"`
	Links         []bodyCheckLink `json:"links"`
	When          string          `json:"when"`
	Max           int             `json:"max"`
	MaxItems      int             `json:"maxItems"`
	MaxItemLength int             `json:"maxItemLength"`
	Receiver      string          `json:"receiver"`
	Noun          string          `json:"noun"`
	Label         string          `json:"label"`
	Owner         string          `json:"owner"`
	Item          string          `json:"item"`
	Items         string          `json:"items"`
	Channel       string          `json:"channel"`
}

type bodyCheckLink struct {
	Type          string `json:"type"`
	TextShowsHost bool   `json:"textShowsHost"`
}

// packBodyChecks are the checks that the stored action declares, then the
// checks that the built-in pack of the same kind declares in this version.
// A declaration only adds checks: guardPackBody always runs the core checks.
func packBodyChecks(kind string, definition any) ([]bodyCheck, error) {
	var checks []bodyCheck
	if declared := jsGet(definition, "bodyChecks"); declared != nil {
		if err := json.Unmarshal([]byte(jsStringify(declared, false)), &checks); err != nil {
			return nil, fmt.Errorf("pack action %s has body checks that OpenNeko cannot read. Update the pack to continue", kind)
		}
	}
	checks = append(checks, builtinActionWords()[kind].BodyChecks...)
	known := packs.BodyCheckNames()
	for _, c := range checks {
		if !slices.Contains(known, c.Check) {
			return nil, fmt.Errorf("pack action %s names the body check %q, which this OpenNeko does not know. Update OpenNeko or the pack to continue", kind, c.Check)
		}
	}
	return checks, nil
}

// checkPackBody runs the body checks of a pack action and the org's answer
// rule for a channel that the action posts to.
func (a *API) checkPackBody(ctx context.Context, orgID, kind string, definition, body any) (any, error) {
	checks, err := packBodyChecks(kind, definition)
	if err != nil {
		return nil, err
	}
	guarded, err := guardPackBody(kind, checks, body)
	if err != nil {
		return nil, err
	}
	for _, c := range checks {
		if c.Check == "channelReplyRule" {
			if err := a.channelPlaceProblem(ctx, orgID, kind, c, guarded); err != nil {
				return nil, err
			}
		}
	}
	return guarded, nil
}

// guardPackBody checks a pack action's body before it is proposed and
// again before it runs. The action's declared checks run first, then the
// core checks, which no declaration can turn off: no field may hold a media
// URL that the receiver fetches, a link must show its real host, a raw
// MIME message must be safe, and HTML in any text must load no URL.
func guardPackBody(kind string, checks []bodyCheck, body any) (any, error) {
	if obj, _ := body.(*jsObj); obj != nil {
		for _, c := range checks {
			if why := c.apply(obj); why != "" {
				return nil, fmt.Errorf("pack action %s: %s", kind, why)
			}
		}
	}
	if why := coreBodyProblem(body); why != "" {
		return nil, fmt.Errorf("pack action %s: %s", kind, why)
	}
	return body, nil
}

// guardPackParams runs the core checks on the query and the path values of
// a pack action.
func guardPackParams(kind string, params ...any) error {
	for _, p := range params {
		if why := coreBodyProblem(p); why != "" {
			return fmt.Errorf("pack action %s: %s", kind, why)
		}
	}
	return nil
}

var mediaURLKey = regexp.MustCompile(`(?i)(?:^|_)(?:image|icon|thumb|thumbnail|video|avatar|logo|photo|picture)_?(?:url|uri|src)$`)

func coreBodyProblem(v any) string {
	if found := fetchedField(v, func(k string) bool { return mediaURLKey.MatchString(k) }, nil); found != "" {
		return fetchedMessage(found, "")
	}
	if why := linkTextProblem(v); why != "" {
		return why
	}
	if why := rawMIMEProblem(v, []string{"raw"}); why != "" {
		return why
	}
	return htmlFetchInStrings(v)
}

func (c bodyCheck) apply(obj *jsObj) string {
	switch c.Check {
	case "fetchedFields":
		if found := fetchedField(obj, func(k string) bool { return slices.Contains(c.Fields, k) }, c.BlockTypes); found != "" {
			return fetchedMessage(found, c.Receiver)
		}
	case "linkText":
		return linkTextProblem(obj)
	case "linksOnly":
		where := "in its " + strings.Join(c.Fields, " or ")
		for _, k := range c.Fields {
			if why := urlOutsideLinks(obj.vals[k], "", "", c.Links, where); why != "" {
				return why
			}
		}
	case "switchOff":
		if _, has := obj.vals[c.When]; c.When == "" || has {
			for _, k := range c.Fields {
				obj.set(k, false)
			}
		}
	case "textLimit":
		if s, ok := obj.vals[c.Field].(string); ok && utf8.RuneCountInString(s) > c.Max {
			return fmt.Sprintf("the %s has %d characters; %s needs at most %d", or(c.Label, c.Field), utf8.RuneCountInString(s), withArticle(or(c.Owner, "message")), c.Max)
		}
	case "listLimit":
		return c.listProblem(obj.vals[c.Field])
	case "noAttachments":
		for _, k := range c.Fields {
			if _, has := obj.vals[k]; has {
				return fmt.Sprintf("the %s holds %s. %s fetches an attachment from its path; OpenNeko sends no attachment",
					or(c.Noun, "message"), k, capitalize(or(c.Receiver, "the receiver")))
			}
		}
	case "safeHTML":
		for _, k := range c.Fields {
			if h, ok := obj.vals[k].(string); ok {
				safe, err := safeEmailHTML(h)
				if err != nil {
					return fmt.Sprintf("the %s HTML does not parse", or(c.Noun, "message"))
				}
				obj.set(k, safe)
			}
		}
	case "mimeMessage":
		return rawMIMEProblem(obj, c.Fields)
	}
	return ""
}

func (c bodyCheck) listProblem(v any) string {
	if v == nil {
		return ""
	}
	owner, item := or(c.Owner, "message"), or(c.Item, "item")
	items := or(c.Items, item+"s")
	list, ok := v.([]any)
	if !ok {
		return fmt.Sprintf("%s must be a list of %s texts", c.Field, owner)
	}
	if len(list) > c.MaxItems {
		return fmt.Sprintf("the %s has %d %s; %s takes at most %d", owner, len(list), items, withArticle(owner), c.MaxItems)
	}
	for _, q := range list {
		s, ok := q.(string)
		if !ok {
			return "each " + item + " must be text"
		}
		if n := utf8.RuneCountInString(s); n > c.MaxItemLength {
			words := strings.Fields(item)
			return fmt.Sprintf("%s has %d characters; %s needs at most %d", withArticle(item), n, withArticle(words[len(words)-1]), c.MaxItemLength)
		}
	}
	return ""
}

func or(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func fetchedMessage(found, receiver string) string {
	return "the message holds " + found + ", which " + or(receiver, "the receiver") + " fetches. OpenNeko posts no image from a URL; put the link in the text"
}

var urlShaped = regexp.MustCompile(`(?i)^\s*(?:[a-z][a-z0-9+.-]*://|//|data:|www\.)`)

// urlOutsideLinks refuses every URL in v except the url of an object whose
// type is a declared link type. That url must be an http, https or mailto
// link, and its text must name its host where the link type asks for it.
func urlOutsideLinks(v any, key, parentType string, links []bodyCheckLink, where string) string {
	linkType := func(t string) (bodyCheckLink, bool) {
		for _, l := range links {
			if l.Type == t {
				return l, true
			}
		}
		return bodyCheckLink{}, false
	}
	switch x := v.(type) {
	case string:
		lower, value := strings.ToLower(key), strings.TrimSpace(x)
		wholeURL := urlShaped.MatchString(value) && !strings.ContainsAny(value, " \t\r\n")
		if value == "" || !wholeURL && !strings.Contains(lower, "url") && !strings.Contains(lower, "link") {
			return ""
		}
		if _, ok := linkType(parentType); ok && key == "url" {
			return ""
		}
		return fmt.Sprintf("the message holds the URL %s %q %s. Put the link in the text", key, x, where)
	case *jsObj:
		t, _ := x.vals["type"].(string)
		if l, ok := linkType(t); ok {
			if u, ok := x.vals["url"].(string); ok {
				host, valid := linkHost(u)
				if !valid {
					return fmt.Sprintf("the %s link %q is not an http, https or mailto link", t, u)
				}
				if shown := shownText(x.vals["text"]); l.TextShowsHost && shown != "" && !showsHost(shown, host) {
					return fmt.Sprintf("the %s text %q hides its host %s; name the host in the text", t, shown, host)
				}
			}
		}
		for _, k := range x.ordered() {
			if why := urlOutsideLinks(x.vals[k], k, t, links, where); why != "" {
				return why
			}
		}
	case []any:
		for _, item := range x {
			if why := urlOutsideLinks(item, key, parentType, links, where); why != "" {
				return why
			}
		}
	}
	return ""
}

func shownText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case *jsObj:
		s, _ := x.vals["text"].(string)
		return s
	}
	return ""
}

func fetchedField(v any, fetched func(string) bool, blockTypes []string) string {
	switch x := v.(type) {
	case *jsObj:
		if t, _ := x.vals["type"].(string); t != "" && slices.Contains(blockTypes, t) {
			return withArticle(t) + " block"
		}
		for _, k := range x.ordered() {
			if s, ok := x.vals[k].(string); ok && fetched(k) && strings.TrimSpace(s) != "" {
				return fmt.Sprintf("%s %q", k, s)
			}
			if found := fetchedField(x.vals[k], fetched, blockTypes); found != "" {
				return found
			}
		}
	case []any:
		for _, item := range x {
			if found := fetchedField(item, fetched, blockTypes); found != "" {
				return found
			}
		}
	}
	return ""
}

var markupLink = regexp.MustCompile(`<((?:https?|mailto):[^|>]+)\|([^>]*)>`)

func linkTextProblem(v any) string {
	switch x := v.(type) {
	case string:
		for _, m := range markupLink.FindAllStringSubmatch(x, -1) {
			if host, _ := linkHost(m[1]); !showsHost(m[2], host) {
				return fmt.Sprintf("the link text %q hides its host %s; name the host in the text", m[2], host)
			}
		}
	case *jsObj:
		for _, k := range x.ordered() {
			if why := linkTextProblem(x.vals[k]); why != "" {
				return why
			}
		}
	case []any:
		for _, item := range x {
			if why := linkTextProblem(item); why != "" {
				return why
			}
		}
	}
	return ""
}

var looksLikeHTML = regexp.MustCompile(`<[A-Za-z!/][^>]*>`)

func htmlFetchInStrings(v any) string {
	switch x := v.(type) {
	case string:
		if looksLikeHTML.MatchString(x) {
			return htmlProblem(x)
		}
	case *jsObj:
		for _, k := range x.ordered() {
			if found := htmlFetchInStrings(x.vals[k]); found != "" {
				return found
			}
		}
	case []any:
		for _, item := range x {
			if found := htmlFetchInStrings(item); found != "" {
				return found
			}
		}
	}
	return ""
}

var (
	cssFetch    = regexp.MustCompile(`(?i)(?:url|image-set|image|cross-fade|element|src|paint|expression)\s*\(|@import|@font-face|behavior\s*:|-moz-binding`)
	cssComment  = regexp.MustCompile(`(?s)/\*.*?(?:\*/|$)`)
	cssEscape   = regexp.MustCompile(`\\(?:([0-9a-fA-F]{1,6})[ \t\r\n\f]?|(\n)|(.))`)
	fetchAttrs  = map[string]bool{"src": true, "srcset": true, "background": true, "poster": true, "data": true, "lowsrc": true, "dynsrc": true, "xlink:href": true}
	fetchTags   = map[atom.Atom]bool{atom.Img: true, atom.Image: true, atom.Picture: true, atom.Source: true, atom.Video: true, atom.Audio: true, atom.Iframe: true, atom.Frame: true, atom.Object: true, atom.Embed: true, atom.Link: true, atom.Script: true, atom.Track: true, atom.Svg: true, atom.Meta: true, atom.Base: true, atom.Form: true}
	allowedTags = map[atom.Atom]bool{atom.P: true, atom.Br: true, atom.Div: true, atom.Span: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
		atom.Strong: true, atom.B: true, atom.Em: true, atom.I: true, atom.U: true, atom.Ul: true, atom.Ol: true, atom.Li: true, atom.A: true, atom.Table: true, atom.Thead: true,
		atom.Tbody: true, atom.Tfoot: true, atom.Tr: true, atom.Th: true, atom.Td: true, atom.Code: true, atom.Pre: true, atom.Blockquote: true, atom.Hr: true, atom.Small: true}
	cellAttrs  = map[string]bool{"colspan": true, "rowspan": true}
	hiddenTags = map[atom.Atom]bool{atom.Noscript: true, atom.Noembed: true, atom.Noframes: true}
)

// cssLoads checks the CSS as written, without comments, and with its
// escapes decoded, so "\75 rl(" and "u/**/rl(" count as url(.
func cssLoads(s string) bool {
	stripped := cssComment.ReplaceAllString(s, "")
	return cssFetch.MatchString(s) || cssFetch.MatchString(stripped) || cssFetch.MatchString(decodeCSSEscapes(stripped)) ||
		cssFetch.MatchString(decodeCSSEscapes(s))
}

func decodeCSSEscapes(s string) string {
	return cssEscape.ReplaceAllStringFunc(s, func(m string) string {
		sub := cssEscape.FindStringSubmatch(m)
		switch {
		case sub[1] != "":
			var r rune
			_, _ = fmt.Sscanf(sub[1], "%x", &r)
			if r == 0 || r > utf8.MaxRune {
				return "\uFFFD"
			}
			return string(r)
		case sub[2] != "":
			return ""
		}
		return sub[3]
	})
}

func parseFragment(s string) ([]*html.Node, error) {
	return html.ParseFragmentWithOptions(strings.NewReader(s), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body},
		html.ParseOptionEnableScripting(false))
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func linkHost(href string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return strings.ToLower(u.Hostname()), u.Hostname() != ""
	case "mailto":
		return "", true
	}
	return "", false
}

func showsHost(text, host string) bool {
	return host == "" || strings.Contains(strings.ToLower(text), host)
}

func hostFollows(n *html.Node, host string) bool {
	return n.NextSibling != nil && n.NextSibling.Type == html.TextNode && strings.HasPrefix(n.NextSibling.Data, " ("+host+")")
}

// htmlProblem names the first thing in HTML that fetches a URL or a link
// whose text hides its host; "" means the HTML is safe as it is.
func htmlProblem(s string) string {
	doc, err := html.ParseWithOptions(strings.NewReader(s), html.ParseOptionEnableScripting(false))
	if err != nil {
		return "the HTML does not parse"
	}
	var found string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != "" {
			return
		}
		if n.Type == html.ElementNode {
			if fetchTags[n.DataAtom] {
				found = "the HTML holds a <" + n.Data + "> element, which loads content from a URL"
				return
			}
			if hiddenTags[n.DataAtom] {
				found = "the HTML holds a <" + n.Data + "> element, which a mail program can show in a different way"
				return
			}
			if n.DataAtom == atom.Style && cssLoads(nodeText(n)) {
				found = "the HTML style loads a URL"
				return
			}
			for _, a := range n.Attr {
				key := strings.ToLower(a.Key)
				if a.Namespace != "" {
					key = a.Namespace + ":" + key
				}
				if fetchAttrs[key] || key == "style" && cssLoads(a.Val) {
					found = "the HTML attribute " + key + " loads a URL"
					return
				}
			}
			if n.DataAtom == atom.A {
				href := attr(n, "href")
				host, ok := linkHost(href)
				if href != "" && !ok {
					found = fmt.Sprintf("the HTML link %q is not an http, https or mailto link", href)
					return
				}
				if !showsHost(nodeText(n), host) && !hostFollows(n, host) {
					found = fmt.Sprintf("the HTML link text %q hides its host %s; name the host in the text", strings.TrimSpace(nodeText(n)), host)
					return
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return found
}

// safeEmailHTML keeps text, the allowed tags, the cell spans and http,
// https and mailto links. It drops every other element with its content
// when the element loads or runs something, and keeps the text of the
// rest. A link whose text does not name its host gets the host after it.
func safeEmailHTML(s string) (string, error) {
	nodes, err := parseFragment(s)
	if err != nil {
		return "", fmt.Errorf("the email HTML does not parse")
	}
	var out bytes.Buffer
	var write func(*html.Node) error
	children := func(n *html.Node) error {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if err := write(c); err != nil {
				return err
			}
		}
		return nil
	}
	write = func(n *html.Node) error {
		switch n.Type {
		case html.TextNode:
			out.WriteString(html.EscapeString(n.Data))
			return nil
		case html.ElementNode:
		default:
			return children(n)
		}
		if fetchTags[n.DataAtom] || n.DataAtom == atom.Style || n.DataAtom == atom.Head || n.DataAtom == atom.Title || n.DataAtom == atom.Template || hiddenTags[n.DataAtom] {
			return nil
		}
		if !allowedTags[n.DataAtom] {
			return children(n)
		}
		el := &html.Node{Type: html.ElementNode, Data: n.Data, DataAtom: n.DataAtom}
		var host string
		keep := true
		for _, a := range n.Attr {
			key := strings.ToLower(a.Key)
			switch {
			case n.DataAtom == atom.A && key == "href":
				h, ok := linkHost(a.Val)
				if !ok {
					keep = false
					continue
				}
				host = h
				el.Attr = append(el.Attr, html.Attribute{Key: "href", Val: strings.TrimSpace(a.Val)})
			case cellAttrs[key]:
				el.Attr = append(el.Attr, html.Attribute{Key: key, Val: a.Val})
			}
		}
		if n.DataAtom == atom.A && !keep {
			return children(n)
		}
		if n.DataAtom == atom.Br || n.DataAtom == atom.Hr {
			return html.Render(&out, el)
		}
		out.WriteString("<" + el.Data)
		for _, a := range el.Attr {
			out.WriteString(" " + a.Key + `="` + html.EscapeString(a.Val) + `"`)
		}
		out.WriteString(">")
		if err := children(n); err != nil {
			return err
		}
		out.WriteString("</" + el.Data + ">")
		if n.DataAtom == atom.A && !showsHost(nodeText(n), host) && !hostFollows(n, host) {
			out.WriteString(" (" + html.EscapeString(host) + ")")
		}
		return nil
	}
	for _, n := range nodes {
		if err := write(n); err != nil {
			return "", err
		}
	}
	return out.String(), nil
}

// rawMIMEProblem checks each named field, at any depth, as a whole email
// message in base64url: each HTML part must be safe as it is.
func rawMIMEProblem(v any, fields []string) string {
	switch x := v.(type) {
	case *jsObj:
		for _, k := range x.ordered() {
			if s, ok := x.vals[k].(string); ok && slices.Contains(fields, k) {
				if why := mimeMessageProblem(s); why != "" {
					return why
				}
				continue
			}
			if why := rawMIMEProblem(x.vals[k], fields); why != "" {
				return why
			}
		}
	case []any:
		for _, item := range x {
			if why := rawMIMEProblem(item, fields); why != "" {
				return why
			}
		}
	}
	return ""
}

var errRawNotBase64 = errors.New("the raw message is not base64")

var mimeCharsets = []string{"utf-8", "us-ascii", "iso-8859-1"}

func decodeRawMessage(raw string) (*mail.Message, error) {
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(strings.TrimSpace(raw), "="))
	if err != nil {
		if data, err = base64.StdEncoding.DecodeString(strings.TrimSpace(raw)); err != nil {
			return nil, errRawNotBase64
		}
	}
	return mail.ReadMessage(bytes.NewReader(data))
}

func mimeMessageProblem(raw string) string {
	msg, err := decodeRawMessage(raw)
	if errors.Is(err, errRawNotBase64) {
		return err.Error()
	}
	if err != nil {
		return "the raw message does not parse as an email"
	}
	return mimePartProblem(msg.Header.Get("Content-Type"), msg.Header.Get("Content-Transfer-Encoding"), msg.Body, 0)
}

func mimePartProblem(contentType, encoding string, body io.Reader, depth int) string {
	if depth > 8 {
		return "the raw message nests its parts too deep"
	}
	media, params, err := mime.ParseMediaType(contentType)
	if contentType == "" {
		media, err = "text/plain", nil
	}
	if err != nil {
		return "the raw message has a part with a bad Content-Type"
	}
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "quoted-printable":
		body = quotedprintable.NewReader(body)
	case "base64":
		body = base64.NewDecoder(base64.StdEncoding, &newlineStripper{r: body})
	}
	if strings.HasPrefix(media, "text/") {
		if media == "text/x-amp-html" {
			return "the raw message holds an AMP part; OpenNeko sends no AMP email"
		}
		if charset := strings.ToLower(strings.TrimSpace(params["charset"])); charset != "" && !slices.Contains(mimeCharsets, charset) {
			return "the raw message has a text part in the character set " + charset + "; use utf-8"
		}
	}
	switch {
	case strings.HasPrefix(media, "multipart/"):
		r := multipart.NewReader(body, params["boundary"])
		for {
			part, err := r.NextRawPart()
			if err == io.EOF {
				return ""
			}
			if err != nil {
				return "the raw message has a part that does not parse"
			}
			if why := mimePartProblem(part.Header.Get("Content-Type"), part.Header.Get("Content-Transfer-Encoding"), part, depth+1); why != "" {
				return why
			}
		}
	case media == "text/html":
		text, err := io.ReadAll(io.LimitReader(body, 4<<20))
		if err != nil {
			return "the raw message has an HTML part that does not decode"
		}
		return htmlProblem(string(text))
	case media == "text/plain":
		return ""
	case strings.HasPrefix(media, "text/"):
		return "the raw message holds a " + media + " part; OpenNeko sends only plain text and HTML"
	}
	return "the raw message holds a " + media + " part; OpenNeko sends no attachment"
}

type newlineStripper struct{ r io.Reader }

func (s *newlineStripper) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	out := p[:0]
	for _, b := range p[:n] {
		if b != '\r' && b != '\n' {
			out = append(out, b)
		}
	}
	return len(out), err
}
