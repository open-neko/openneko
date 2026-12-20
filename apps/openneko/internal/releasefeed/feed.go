// Package releasefeed reads the public feed of OpenNeko releases. The check
// sends a plain GET with a generic user agent and nothing about the install.
package releasefeed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// DefaultURL is the latest release of the public repository.
	DefaultURL = "https://api.github.com/repos/open-neko/openneko/releases/latest"
	// URLEnv names another feed, such as a private mirror or a file.
	URLEnv = "OPENNEKO_UPDATE_FEED"
	// SwitchEnv turns the check off with "off".
	SwitchEnv = "OPENNEKO_UPDATE_CHECK"
	// UserAgent is the only header that tells the feed who asks.
	UserAgent = "openneko-update-check"

	maxFeedBytes   = 1 << 20
	maxSummaryRune = 1200
	maxSummaryLine = 12
)

// Fetcher reads the feed at an address.
type Fetcher func(ctx context.Context, address string) ([]byte, error)

// On is false when the switch says off.
func On(getenv func(string) string) bool {
	switch strings.ToLower(strings.TrimSpace(getenv(SwitchEnv))) {
	case "off", "false", "0", "no":
		return false
	}
	return true
}

// Address is the feed address from the environment, else DefaultURL.
func Address(getenv func(string) string) string {
	if v := strings.TrimSpace(getenv(URLEnv)); v != "" {
		return v
	}
	return DefaultURL
}

var client = &http.Client{Timeout: 10 * time.Second}

// Fetch reads an https or http address with a plain GET, or a file:// address
// from the disk. It sends no cookie, no id and no version.
func Fetch(ctx context.Context, address string) ([]byte, error) {
	if p, ok := windowsFilePath(address); ok {
		return readFeedFile(p)
	}
	u, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "file":
		p := u.Path
		if filepath.VolumeName(strings.TrimPrefix(p, "/")) != "" {
			p = p[1:]
		}
		return readFeedFile(filepath.FromSlash(p))
	case "https", "http":
	default:
		return nil, fmt.Errorf("the update feed must be an https, http or file address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the update feed answered HTTP %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, maxFeedBytes))
}

func windowsFilePath(address string) (string, bool) {
	const prefix = "file://"
	if len(address) < len(prefix) || !strings.EqualFold(address[:len(prefix)], prefix) {
		return "", false
	}
	rest := address[len(prefix):]
	if filepath.VolumeName(rest) == "" {
		return "", false
	}
	return rest, true
}

func readFeedFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxFeedBytes))
}

// Release is what the notice shows. Summary is plain text with no link and
// no markup.
type Release struct {
	Version         string   `json:"version"`
	PublishedAt     string   `json:"publishedAt,omitempty"`
	Summary         []string `json:"summary"`
	Security        bool     `json:"security"`
	DatabaseChanges bool     `json:"databaseChanges"`
}

type feed struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	PublishedAt string `json:"published_at"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
	Security    *bool  `json:"security"`
	Database    *bool  `json:"database_changes"`
}

// Parse reads one release in the GitHub release shape. A draft or a
// pre-release gives an error.
func Parse(raw []byte) (Release, error) {
	var f feed
	if err := json.Unmarshal(raw, &f); err != nil {
		return Release{}, err
	}
	v, ok := ParseVersion(f.TagName)
	if !ok {
		return Release{}, errors.New("the update feed names no released version")
	}
	if f.Draft || f.Prerelease || v.pre != "" {
		return Release{}, errors.New("the update feed names a pre-release")
	}
	lines, security, database := summarize(f.Body)
	out := Release{Version: v.String(), Summary: lines, Security: security, DatabaseChanges: database}
	if t, err := time.Parse(time.RFC3339, f.PublishedAt); err == nil {
		out.PublishedAt = t.UTC().Format(time.RFC3339)
	}
	if strings.Contains(strings.ToLower(f.Name), "security") {
		out.Security = true
	}
	if f.Security != nil {
		out.Security = *f.Security
	}
	if f.Database != nil {
		out.DatabaseChanges = *f.Database
	}
	return out, nil
}

var (
	mdLink     = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	commitRef  = regexp.MustCompile(`\(\s*\[?[0-9a-f]{7,40}\]?\s*\)|\(\s*#\d+\s*\)`)
	scriptTag  = regexp.MustCompile(`(?is)<(script|style)\b.*?</(script|style)\s*>`)
	htmlTag    = regexp.MustCompile(`<[^>]*>`)
	bareURL    = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://\S+`)
	scopeBold  = regexp.MustCompile(`\*\*([^*]+):\*\*`)
	markup     = regexp.MustCompile("[*_`#>|~]+")
	controls   = regexp.MustCompile(`[\x00-\x08\x0b-\x1f\x7f]`)
	space      = regexp.MustCompile(`\s+`)
	dbScope    = regexp.MustCompile(`(?i)\*\*(db|database|migrations?|schema):\*\*`)
	secScope   = regexp.MustCompile(`(?i)\*\*security:\*\*`)
	dbHeading  = regexp.MustCompile(`(?i)^#+\s*(database|migrations?)`)
	secHeading = regexp.MustCompile(`(?i)^#+\s*security`)
)

// summarize turns the release body into short plain lines. It keeps the
// section titles and the items, and drops links, commit references and
// markup.
func summarize(body string) (lines []string, security, database bool) {
	total := 0
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if secHeading.MatchString(trimmed) || secScope.MatchString(trimmed) {
			security = true
		}
		if dbHeading.MatchString(trimmed) || dbScope.MatchString(trimmed) {
			database = true
		}
		heading := strings.HasPrefix(trimmed, "#")
		if heading && strings.Count(trimmed, "#") <= 2 && mdLink.MatchString(trimmed) {
			continue
		}
		s := scriptTag.ReplaceAllString(trimmed, "")
		s = htmlTag.ReplaceAllString(s, "")
		s = mdLink.ReplaceAllString(s, "$1")
		s = commitRef.ReplaceAllString(s, "")
		s = bareURL.ReplaceAllString(s, "")
		s = scopeBold.ReplaceAllString(s, "")
		bullet := strings.HasPrefix(s, "* ") || strings.HasPrefix(s, "- ")
		if bullet {
			s = s[2:]
		}
		s = markup.ReplaceAllString(s, "")
		s = controls.ReplaceAllString(s, "")
		s = strings.TrimSpace(space.ReplaceAllString(s, " "))
		if s == "" {
			continue
		}
		if r, size := utf8.DecodeRuneInString(s); unicode.IsLower(r) {
			s = string(unicode.ToUpper(r)) + s[size:]
		}
		if bullet {
			s = "• " + s
		}
		if len(lines) == maxSummaryLine || total+utf8.RuneCountInString(s) > maxSummaryRune {
			lines = append(lines, "…")
			break
		}
		total += utf8.RuneCountInString(s)
		lines = append(lines, s)
	}
	return lines, security, database
}

// Version is a semantic version.
type Version struct {
	major, minor, patch int
	pre                 string
}

var versionPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

// ParseVersion reads "v7.4.0" or "7.4.0".
func ParseVersion(s string) (Version, bool) {
	m := versionPattern.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return Version{}, false
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	patch, _ := strconv.Atoi(m[3])
	return Version{major, minor, patch, m[4]}, true
}

func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch)
	if v.pre != "" {
		s += "-" + v.pre
	}
	return s
}

// Newer is true when v comes after o.
func (v Version) Newer(o Version) bool {
	if v.major != o.major {
		return v.major > o.major
	}
	if v.minor != o.minor {
		return v.minor > o.minor
	}
	if v.patch != o.patch {
		return v.patch > o.patch
	}
	return v.pre == "" && o.pre != ""
}

// NewerThan is true when the version a is a newer release than b. A version
// that does not parse, such as a development build, is never older.
func NewerThan(a, b string) bool {
	va, ok := ParseVersion(a)
	if !ok {
		return false
	}
	vb, ok := ParseVersion(b)
	if !ok {
		return false
	}
	return va.Newer(vb)
}
