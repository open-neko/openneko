package webfront

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

type changeDiff struct {
	attr          string
	before, after any
}

// changeDiffs lists the fields of after whose value differs from before.
func changeDiffs(before, after any) []changeDiff {
	a := asJSObj(after)
	if a == nil {
		return nil
	}
	b := asJSObj(before)
	var out []changeDiff
	for _, k := range a.ordered() {
		var was any
		if b != nil {
			was = b.vals[k]
		}
		if was != nil && jsCanonicalEqual(was, a.vals[k]) {
			continue
		}
		out = append(out, changeDiff{attr: plainWords(k), before: was, after: a.vals[k]})
	}
	return out
}

func changeValue(v any) string {
	switch x := v.(type) {
	case float64:
		whole, frac := math.Modf(math.Abs(x))
		s := groupThousands(int(whole))
		if frac != 0 {
			s += strings.TrimPrefix(strconv.FormatFloat(frac, 'f', -1, 64), "0")
		}
		if x < 0 {
			s = "-" + s
		}
		return s
	case string:
		if strings.TrimSpace(x) == "" {
			return "empty"
		}
		return factValue(x)
	case bool:
		return map[bool]string{true: "yes", false: "no"}[x]
	}
	return ""
}

func changeRowSentence(ref, effect string, entity string, diffs []changeDiff) string {
	switch effect {
	case "create":
		return "Add the " + entity + " " + ref + "."
	case "delete":
		return "Remove the " + entity + " " + ref + "."
	}
	if len(diffs) == 1 {
		d := diffs[0]
		from, to := changeValue(d.before), changeValue(d.after)
		switch {
		case from != "" && to != "":
			return fmt.Sprintf("Change the %s of %s from %s to %s.", d.attr, ref, from, to)
		case to != "":
			return fmt.Sprintf("Set the %s of %s to %s.", d.attr, ref, to)
		}
		return fmt.Sprintf("Change the %s of %s.", d.attr, ref)
	}
	var parts []string
	for _, d := range diffs {
		from, to := changeValue(d.before), changeValue(d.after)
		if from != "" && to != "" {
			parts = append(parts, fmt.Sprintf("%s from %s to %s", d.attr, from, to))
		} else {
			parts = append(parts, d.attr)
		}
	}
	if len(parts) == 0 {
		return "Change the " + entity + " " + ref + "."
	}
	return "Change " + ref + ": " + strings.Join(parts, "; ") + "."
}

func changeDoneSentence(ref string, diffs []changeDiff) string {
	if len(diffs) == 1 {
		if to := changeValue(diffs[0].after); to != "" {
			return fmt.Sprintf("The %s of %s is now %s.", diffs[0].attr, ref, to)
		}
	}
	return "OpenNeko changed " + ref + "."
}

func changeHeadline(entity, effect string, rows int, diffs []changeDiff, undo bool) string {
	if rows > 1 {
		if undo {
			return fmt.Sprintf("Undo changes to %d %ss", rows, entity)
		}
		return fmt.Sprintf("Change %d %ss", rows, entity)
	}
	what := entity
	if effect == "" && len(diffs) == 1 {
		what += " " + diffs[0].attr
	}
	if undo {
		return "Undo " + withArticle(what) + " change"
	}
	switch effect {
	case "create":
		return "Add " + withArticle(entity)
	case "delete":
		return "Remove " + withArticle(entity)
	}
	return "Change " + withArticle(what)
}

// changesetFacts names a prepared change in business words from the
// before and after images that OpenNeko read from the source.
func changesetFacts(payload any) (approvalFacts, bool) {
	preview := asJSObj(jsGet(payload, "preview"))
	if preview == nil {
		return approvalFacts{}, false
	}
	rows, _ := preview.vals["rows"].([]any)
	if len(rows) == 0 {
		return approvalFacts{}, false
	}
	entity := plainWords(jsStringOrEmpty(preview.vals["entity_type"]))
	if entity == "" {
		entity = "record"
	}
	effect := jsStringOrEmpty(preview.vals["effect"])
	undo := jsGet(payload, "inverse_of") != nil
	f := approvalFacts{Lines: []string{}, Flags: []string{}, Plain: true}
	var first []changeDiff
	for i, row := range rows {
		ref := jsStringOrEmpty(jsGet(row, "entity_ref"))
		diffs := changeDiffs(jsGet(row, "before"), jsGet(row, "after"))
		if i == 0 {
			first = diffs
		}
		if len(f.Lines) < factLinesMax {
			f.Lines = append(f.Lines, changeRowSentence(ref, effect, entity, diffs))
		}
	}
	if len(rows) > factLinesMax {
		f.Lines = append(f.Lines, fmt.Sprintf("%d more changes in the details", len(rows)-factLinesMax))
	}
	f.Headline = changeHeadline(entity, effect, len(rows), first, undo)
	return f, true
}

// changesetDoneMessage says in one sentence what an applied change did.
func changesetDoneMessage(op *changesetOperation, rows []changesetStoredRow, minimize bool) string {
	if len(rows) != 1 {
		return fmt.Sprintf("OpenNeko applied all %d changes.", len(rows))
	}
	if minimize {
		return "OpenNeko applied the change."
	}
	ref, entity := rows[0].entityRef, plainWords(op.EntityType)
	if entity == "" {
		entity = "record"
	}
	switch op.Effect {
	case "create":
		return "OpenNeko added the " + entity + " " + ref + "."
	case "delete":
		return "OpenNeko removed the " + entity + " " + ref + "."
	}
	after := changesetExpectedAfterImage(op, rows[0].after)
	return changeDoneSentence(ref, changeDiffs(changesetProjectBeforeImage(rows[0].before, after), after))
}
