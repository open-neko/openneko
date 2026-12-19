// Package diagreport builds the diagnosis report: a plain text file that a
// customer reads before they choose to send it to support. Every line goes
// through one redaction pass, and only fields on the allowlist reach the file.
package diagreport

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

// Kind tells the redaction pass how much text a field may keep.
type Kind int

const (
	// Fact is a short value that the code builds: a version, a state, a count.
	Fact Kind = iota
	// Text is a message from a check: it may quote outside text.
	Text
	// Error is an error line: it keeps its error class, and its first
	// sentence only when the sentence has a known safe form.
	Error
)

const (
	factLimit = 120
	textLimit = 240
)

// Fields is the allowlist. A line with a field that is not here does not
// reach the report.
var Fields = map[string]Kind{
	"version": Fact, "install kind": Fact, "scheduler": Fact, "state store": Fact,
	"operating system": Fact, "architecture": Fact, "go": Fact, "created": Fact,
	"database": Fact, "migrations applied": Fact, "last migration": Fact,
	"migrations pending": Fact, "migrations unknown": Fact,
	"core": Fact, "runner": Text, "data": Text, "file store": Text, "sandbox": Text,
	"computer": Text, "embedding": Fact,
	"scheduler state": Fact, "last success": Fact, "last tick": Fact,
	"consecutive failures": Fact, "scheduler error": Error,
	"pack": Fact, "pack health": Error,
	"jobs waiting": Fact, "jobs running": Fact, "jobs retrying": Fact, "jobs scheduled": Fact,
	"jobs failed (24h)": Fact, "failed job kind": Fact, "recent error": Error,
	"provider": Fact, "provider reachable": Fact, "provider settings": Fact,
	"organizations": Fact, "active users": Fact, "data sources": Fact,
	"workflows": Fact, "bots": Fact,
	"doctor": Text, "log": Text, "web": Text, "update check": Fact,
}

var (
	credURL   = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s/@]*@[^\s]*`)
	pemBlock  = regexp.MustCompile(`-----BEGIN [A-Z ]+-----[\s\S]*?(-----END [A-Z ]+-----|$)`)
	bearer    = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]+`)
	secretKV  = regexp.MustCompile(`(?i)\b([a-z_-]*(?:password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credential|cookie|session|authorization)[a-z_-]*)(\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,;&]+)`)
	keyShape  = regexp.MustCompile(`\b(sk-[A-Za-z0-9_-]{8,}|sk_(?:live|test)_[A-Za-z0-9]{8,}|gh[pousr]_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{20,}|xox[a-z]-[A-Za-z0-9-]{8,}|xapp-[A-Za-z0-9-]{8,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{20,}|ya29\.[A-Za-z0-9._-]+|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*|onk_[a-z]+_[A-Za-z0-9_-]{6,}|\d{6,12}:[A-Za-z0-9_-]{30,})`)
	goDSN     = regexp.MustCompile(`[^\s@(]*@(?:tcp|tcp6|udp|unix)\([^)]*\)\S*`)
	loginKV   = regexp.MustCompile(`(?i)\b(user|username|dbname)(\s*=\s*)("[^"]*"|'[^']*'|[^\s,;&]+)`)
	ipv6      = regexp.MustCompile(`(?i)\[?(?:\b(?:[0-9a-f]{1,4}:){7}[0-9a-f]{1,4}\b|(?:\b[0-9a-f]{1,4}(?::[0-9a-f]{1,4}){0,6})?::(?:[0-9a-f]{1,4}(?::[0-9a-f]{1,4}){0,6}\b)?)(?:%[0-9a-z]+)?\]?`)
	wordRun   = regexp.MustCompile(`^/?(?:[a-z]{1,16}|[0-9]{1,8})(?:[/_-](?:[a-z]{1,16}|[0-9]{1,8}))*/?$`)
	email     = regexp.MustCompile(`(?i)[a-z0-9._%+-]+@[a-z0-9-]+(\.[a-z0-9-]+)*\.[a-z]{2,}`)
	opaque    = regexp.MustCompile(`[A-Za-z0-9+/_=-]{24,}`)
	quoted    = regexp.MustCompile("(^|[^A-Za-z])(\"[^\"]*\"|'[^']*'|`[^`]*`|“[^”]*”|‘[^’]*’|«[^»]*»)")
	jsonish   = regexp.MustCompile(`[\[{][^\[\]{}]*[\]}]`)
	homePath  = regexp.MustCompile(`(?i)(/Users|/home|[A-Z]:\\Users)[/\\][^/\\\s:]+`)
	anyURL    = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*)://([^\s/:?#]+)(:\d+)?[^\s]*`)
	ipv4      = regexp.MustCompile(`\b(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\b`)
	hostname  = regexp.MustCompile(`(?i)\b([a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+([a-z][a-z0-9-]*[a-z])\b`)
	spaces    = regexp.MustCompile(`\s+`)
	fileTypes = map[string]bool{"yaml": true, "yml": true, "json": true, "go": true, "sql": true, "md": true,
		"txt": true, "log": true, "sock": true, "js": true, "mjs": true, "ts": true, "tsx": true,
		"html": true, "css": true, "env": true, "pem": true, "key": true, "toml": true, "sh": true, "token": true}
)

// Redactor is the one redaction pass. Its salt is new for each report.
type Redactor struct {
	salt []byte

	mu     sync.Mutex
	labels map[string]bool
}

// AllowLabel lets an error line keep label, a name that the code built,
// such as a job kind or a pack name, before its first colon.
func (r *Redactor) AllowLabel(label string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.labels == nil {
		r.labels = map[string]bool{}
	}
	r.labels[label] = true
}

// NewRedactor makes a redactor with a random salt.
func NewRedactor() *Redactor {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	return &Redactor{salt: salt}
}

// NewRedactorSalt makes a redactor with the given salt.
func NewRedactorSalt(salt []byte) *Redactor {
	if len(salt) < 8 {
		return NewRedactor()
	}
	return &Redactor{salt: append([]byte(nil), salt...)}
}

// HostCode is the stable short code of a host in this report.
func (r *Redactor) HostCode(host string) string {
	m := hmac.New(sha256.New, r.salt)
	m.Write([]byte(strings.ToLower(strings.TrimSpace(host))))
	return "host-" + hex.EncodeToString(m.Sum(nil))[:6]
}

// Clean runs the deny patterns over one value and cuts it to the limit of
// its kind. A Text or Error value also loses quoted text and data in
// brackets. An Error value keeps a known safe form of its first sentence,
// or only its error class.
func (r *Redactor) Clean(kind Kind, value string) string {
	if kind == Error {
		return r.cleanError(value)
	}
	s := value
	if i := strings.IndexAny(s, "\r\n"); i >= 0 && kind == Text {
		s = s[:i]
	}
	s = pemBlock.ReplaceAllString(s, "[key]")
	if kind == Text {
		for prev := ""; prev != s; {
			prev = s
			s = jsonish.ReplaceAllString(s, "[data]")
		}
		s = quoted.ReplaceAllString(s, "$1[text]")
	}
	s = credURL.ReplaceAllString(s, "[connection address]")
	s = goDSN.ReplaceAllString(s, "[connection address]")
	s = loginKV.ReplaceAllString(s, "$1$2[hidden]")
	s = bearer.ReplaceAllString(s, "$1 [hidden]")
	s = secretKV.ReplaceAllString(s, "$1$2[hidden]")
	s = keyShape.ReplaceAllString(s, "[secret]")
	s = email.ReplaceAllString(s, "[email]")
	s = homePath.ReplaceAllString(s, "~")
	s = anyURL.ReplaceAllStringFunc(s, func(m string) string {
		parts := anyURL.FindStringSubmatch(m)
		if loopback(parts[2]) || coded(parts[2]) {
			return parts[1] + "://" + parts[2] + parts[3]
		}
		return parts[1] + "://" + r.HostCode(parts[2])
	})
	s = ipv4.ReplaceAllStringFunc(s, func(m string) string {
		if loopback(m) || m == "0.0.0.0" {
			return m
		}
		return r.HostCode(m)
	})
	s = ipv6.ReplaceAllStringFunc(s, func(m string) string {
		bare := strings.Trim(m, "[]")
		if bare == "::" || loopback(bare) {
			return m
		}
		return r.HostCode(bare)
	})
	s = hostname.ReplaceAllStringFunc(s, func(m string) string {
		dot := strings.LastIndexByte(m, '.')
		if coded(m) || fileTypes[strings.ToLower(m[dot+1:])] {
			return m
		}
		return r.HostCode(m)
	})
	s = opaque.ReplaceAllStringFunc(s, func(m string) string {
		if wordRun.MatchString(m) {
			return m
		}
		return "[secret]"
	})
	s = strings.TrimSpace(spaces.ReplaceAllString(s, " "))
	limit := factLimit
	if kind == Text {
		limit = textLimit
	}
	if utf8.RuneCountInString(s) > limit {
		s = string([]rune(s)[:limit-1]) + "…"
	}
	return s
}

func loopback(host string) bool {
	h := strings.ToLower(host)
	return h == "localhost" || h == "127.0.0.1" || h == "::1" || h == "[::1]"
}

var hostCode = regexp.MustCompile(`^host-[0-9a-f]{6}$`)

func coded(host string) bool { return hostCode.MatchString(host) }

var errorClasses = []struct {
	class string
	shape *regexp.Regexp
}{
	{"timeout", regexp.MustCompile(`(?i)timeout|timed out|deadline exceeded`)},
	{"cancelled", regexp.MustCompile(`(?i)context canceled|cancelled|canceled`)},
	{"name lookup", regexp.MustCompile(`(?i)no such host|lookup `)},
	{"certificate", regexp.MustCompile(`(?i)x509|certificate|tls`)},
	{"sign-in", regexp.MustCompile(`(?i)\b401\b|\b403\b|unauthori[sz]ed|unauthenticated|forbidden|invalid api key|invalid token|expired token|authentication failed|login`)},
	{"rate limit", regexp.MustCompile(`(?i)\b429\b|too many requests|rate limit|quota`)},
	{"network", regexp.MustCompile(`(?i)connection refused|connection reset|no route to host|network is unreachable|broken pipe|\beof\b|dial `)},
	{"not found", regexp.MustCompile(`(?i)\b404\b|not found|does not exist|no rows`)},
	{"permission", regexp.MustCompile(`(?i)permission denied|access denied|not permitted`)},
	{"outside service", regexp.MustCompile(`(?i)\b5\d\d\b|bad gateway|service unavailable|internal server error`)},
	{"database", regexp.MustCompile(`(?i)sqlstate|duplicate key|deadlock|relation |violates`)},
	{"data format", regexp.MustCompile(`(?i)json|unmarshal|parse|invalid character|decode`)},
}

// ErrorClass is the stable class of an error text.
func ErrorClass(text string) string {
	for _, c := range errorClasses {
		if c.shape.MatchString(text) {
			return c.class
		}
	}
	return "other"
}

// statusNouns are the class words that a status sentence keeps; the other
// words of its subject can name customer data.
var statusNouns = map[string]bool{
	"bucket": true, "column": true, "database": true, "feed": true, "file": true, "folder": true, "host": true,
	"key": true, "keys": true, "list": true, "model": true, "pack": true, "provider": true, "queue": true,
	"scheduler": true, "server": true, "service": true, "setting": true, "settings": true, "source": true,
	"table": true, "token": true, "url": true, "workflow": true,
}

const (
	safeAddr = `(?:host-[0-9a-f]{6}|localhost|127\.0\.0\.1|\[::1\]|0\.0\.0\.0)(?::\d{1,5})?`
	safeWord = `[a-z][a-z_]*`
)

var (
	errorLabel = regexp.MustCompile(`^([A-Za-z0-9_.-]+(?: host-[0-9a-f]{6})?|uploaded pack host-[0-9a-f]{6}): `)
	cleanLine  = regexp.MustCompile(`^(timeout|cancelled|name lookup|certificate|sign-in|rate limit|network|not found|permission|outside service|database|data format|other) error: (.+)$`)
	statusOut  = regexp.MustCompile(`^\(a ([a-z]+)\) (?:cannot be read|is not reachable|did not answer|timed out|is not set|is missing)$`)
	statusLine = regexp.MustCompile(`^(?:the )?(?:` + safeWord + ` ){0,4}(` + safeWord + `) (cannot be read|is not reachable|did not answer|timed out|is not set|is missing)$`)
	safeShapes = []*regexp.Regexp{
		regexp.MustCompile(`^(?:dial|read|write) (?:tcp|udp|unix)(?: ` + safeAddr + `)?(?:->` + safeAddr + `)?: (?:connect: )?(?:connection refused|connection reset by peer|i/o timeout|broken pipe|no route to host|network is unreachable)$`),
		regexp.MustCompile(`^lookup ` + safeAddr + `(?: on ` + safeAddr + `)?: (?:no such host|i/o timeout|server misbehaving)$`),
		regexp.MustCompile(`^context (?:deadline exceeded|canceled)$`),
		regexp.MustCompile(`^(?:unexpected )?EOF$`),
		regexp.MustCompile(`^(?:HTTP|status|status code) \d{3}(?: [A-Za-z ]{1,40})?$`),
		regexp.MustCompile(`^job (?:timed out|cancelled|was cancelled|panicked)$`),
		regexp.MustCompile(`^(?:too many requests|rate limit exceeded|permission denied|not found|unauthorized|forbidden)$`),
	}
	firstSentence = regexp.MustCompile(`^[^\r\n]*?(?:\.\s|$|\r|\n)`)
)

// cleanError keeps the code-built label of an error line, the error class
// and the redacted first sentence when it has a known safe form.
func (r *Redactor) cleanError(value string) string {
	label := ""
	if m := errorLabel.FindStringSubmatch(value); m != nil {
		r.mu.Lock()
		known := r.labels[m[1]]
		r.mu.Unlock()
		if known {
			label = m[1] + ": "
		}
		value = value[len(m[0]):]
	}
	if m := cleanLine.FindStringSubmatch(value); m != nil && r.safeRest(m[2]) {
		return label + value
	}
	sentence := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(firstSentence.FindString(value)), "."))
	clean := r.Clean(Text, sentence)
	class := ErrorClass(value)
	if m := statusLine.FindStringSubmatch(clean); m != nil {
		noun := "part"
		if statusNouns[m[1]] {
			noun = m[1]
		}
		return label + class + " error: (a " + noun + ") " + m[2]
	}
	for _, shape := range safeShapes {
		if shape.MatchString(clean) {
			return label + class + " error: " + clean
		}
	}
	return label + class + " error: (error text removed)"
}

// safeRest reports whether rest is a form that cleanError writes.
func (r *Redactor) safeRest(rest string) bool {
	if rest == "(error text removed)" {
		return true
	}
	if m := statusOut.FindStringSubmatch(rest); m != nil {
		return m[1] == "part" || statusNouns[m[1]]
	}
	if r.Clean(Text, rest) != rest {
		return false
	}
	for _, shape := range safeShapes {
		if shape.MatchString(rest) {
			return true
		}
	}
	return false
}
