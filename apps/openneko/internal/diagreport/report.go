package diagreport

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Line is one field and its value.
type Line struct {
	Field string `json:"field"`
	Value string `json:"value"`
	Count int    `json:"count,omitempty"`
}

// Section is a titled group of lines.
type Section struct {
	Title string `json:"title"`
	Lines []Line `json:"lines"`
}

// Report collects the sections. Add puts each value through the redaction
// pass at once.
type Report struct {
	r        *Redactor
	sections []Section
	dropped  int
}

// New starts a report with a new redactor.
func New() *Report { return &Report{r: NewRedactor()} }

// NewSalt starts a report whose host codes use the salt.
func NewSalt(salt []byte) *Report { return &Report{r: NewRedactorSalt(salt)} }

// Redactor is the redaction pass of this report.
func (rep *Report) Redactor() *Redactor { return rep.r }

// Add puts a line in the section. A field off the allowlist does not reach
// the report.
func (rep *Report) Add(section, field, value string) {
	kind, ok := Fields[field]
	if !ok {
		rep.dropped++
		return
	}
	clean := rep.r.Clean(kind, value)
	if clean == "" {
		return
	}
	for i := range rep.sections {
		if rep.sections[i].Title != section {
			continue
		}
		lines := rep.sections[i].Lines
		for j := range lines {
			if kind == Error && lines[j].Field == field && lines[j].Value == clean {
				lines[j].Count = max(lines[j].Count, 1) + 1
				return
			}
		}
		rep.sections[i].Lines = append(lines, Line{Field: field, Value: clean})
		return
	}
	rep.sections = append(rep.sections, Section{Title: section, Lines: []Line{{Field: field, Value: clean}}})
}

// Addf is Add with a format.
func (rep *Report) Addf(section, field, format string, args ...any) {
	rep.Add(section, field, fmt.Sprintf(format, args...))
}

// Merge adds the lines of sections from another report, such as the part
// that web built. The lines go through this report's pass again.
func (rep *Report) Merge(sections []Section) {
	for _, s := range sections {
		title := rep.r.Clean(Fact, s.Title)
		for _, l := range s.Lines {
			if m := errorLabel.FindStringSubmatch(l.Value); Fields[l.Field] == Error && m != nil && cleanLine.MatchString(l.Value[len(m[0]):]) {
				rep.r.AllowLabel(m[1])
			}
			for range max(l.Count, 1) {
				rep.Add(title, l.Field, l.Value)
			}
		}
	}
}

// Sections are the clean sections.
func (rep *Report) Sections() []Section { return rep.sections }

// Header says what the report holds and what it does not hold.
const Header = `OpenNeko diagnosis report

This file helps a support person find a fault. Read all of it before you send it.
It holds: the version, the install kind, health checks, counts, pack names, job kinds and the class of each recent error.
OpenNeko removes the passwords, keys, tokens, connection addresses, email addresses, quoted text and data in brackets that it finds.
An error line keeps its text only when the text has a known safe form. Other error lines show only their class and count.
Host names and IP addresses show as a code such as host-1a2b3c. The same host has the same code in this file.
OpenNeko sends this file nowhere.`

// Text is the report as plain text.
func (rep *Report) Text() string {
	var b strings.Builder
	b.WriteString(Header)
	b.WriteString("\n")
	for _, s := range rep.sections {
		fmt.Fprintf(&b, "\n== %s ==\n", s.Title)
		for _, l := range s.Lines {
			if l.Count > 1 {
				fmt.Fprintf(&b, "%s: %s (%d times)\n", l.Field, l.Value, l.Count)
				continue
			}
			fmt.Fprintf(&b, "%s: %s\n", l.Field, l.Value)
		}
	}
	if rep.dropped > 0 {
		fmt.Fprintf(&b, "\n%d line(s) left out: their field is not on the list of safe fields.\n", rep.dropped)
	}
	return b.String()
}

// JSON is the sections as JSON, for the part that web gives the CLI.
func (rep *Report) JSON() ([]byte, error) {
	return json.Marshal(struct {
		Sections []Section `json:"sections"`
	}{rep.sections})
}
