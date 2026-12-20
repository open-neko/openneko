package packs

import (
	"regexp"
	"slices"
	"strings"
)

var (
	bodyField  = matches(bodyFieldRe, "must be one body field name, such as html")
	bodyFields = array(bodyField, 1)
	checkWords = func(v any, path string) error {
		if err := strMax(1, 40)(v, path); err != nil {
			return err
		}
		if !checkWordsRe.MatchString(v.(string)) {
			return issue(path, "must be plain words: letters, digits, spaces and hyphens")
		}
		return nil
	}
	checkWordsRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 -]*$`)

	bodyCheckRules = map[string]rule{
		"fetchedFields": strictObj(req("check", str(1)), req("fields", bodyFields), opt("blockTypes", array(bodyField, 1)),
			opt("receiver", checkWords)),
		"linkText": strictObj(req("check", str(1))),
		"linksOnly": strictObj(req("check", str(1)), req("fields", bodyFields),
			opt("links", array(strictObj(req("type", bodyField), opt("textShowsHost", boolean)), 1))),
		"switchOff": strictObj(req("check", str(1)), req("fields", bodyFields), opt("when", bodyField)),
		"textLimit": strictObj(req("check", str(1)), req("field", bodyField), req("max", integer(1)),
			opt("label", checkWords), opt("owner", checkWords)),
		"listLimit": strictObj(req("check", str(1)), req("field", bodyField), req("maxItems", integer(1)), req("maxItemLength", integer(1)),
			opt("item", checkWords), opt("items", checkWords), opt("owner", checkWords)),
		"noAttachments":    strictObj(req("check", str(1)), req("fields", bodyFields), opt("receiver", checkWords), opt("noun", checkWords)),
		"safeHTML":         strictObj(req("check", str(1)), req("fields", bodyFields), opt("noun", checkWords)),
		"mimeMessage":      strictObj(req("check", str(1)), req("fields", bodyFields)),
		"channelReplyRule": strictObj(req("check", str(1)), req("channel", enum("slack", "telegram")), req("field", bodyField)),
	}
)

// BodyCheckNames are the checks that an action can name in bodyChecks.
func BodyCheckNames() []string {
	names := make([]string, 0, len(bodyCheckRules))
	for name := range bodyCheckRules {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func bodyCheck(v any, path string) error {
	m, ok := v.(map[string]any)
	if !ok {
		return issue(path, "expected object")
	}
	name, _ := m["check"].(string)
	r, known := bodyCheckRules[name]
	if !known {
		return issue(join(path, "check"), "names no known check. Use one of %s", strings.Join(BodyCheckNames(), ", "))
	}
	return r(v, path)
}

var bodyChecksRule = array(bodyCheck, 1)

// apiActionFieldsProblem names a bad label or body check before the action
// rules run, so the error names the field.
func apiActionFieldsProblem(content any) error {
	m, _ := content.(map[string]any)
	if v, has := m["bodyChecks"]; has {
		if err := bodyChecksRule(v, "bodyChecks"); err != nil {
			return err
		}
	}
	if v, has := m["label"]; has {
		if err := strMax(1, 80)(v, "label"); err != nil {
			return err
		}
	}
	return nil
}
