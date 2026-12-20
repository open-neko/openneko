package webfront

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

type changeDiff struct {
	key, attr     string
	before, after any
	none          string
	missing       bool
	cleared       bool
	noUndo        bool
}

// absent is the words for an item that the record does not hold, such as
// "no special price".
func (d changeDiff) absent() string {
	if d.none != "" {
		return d.none
	}
	return "no " + d.attr
}

// changesetUnit is the declared unit of one field of a change: money with
// its currency from a pack input or a field of the row, a percent, a count,
// or a date. unitBy picks another unit from the value of a field of the row.
type changesetUnit struct {
	Unit          string `json:"unit"`
	CurrencyInput string `json:"currencyInput"`
	CurrencyField string `json:"currencyField"`
	UnitBy        *struct {
		Field  string            `json:"field"`
		Values map[string]string `json:"values"`
	} `json:"unitBy"`
	In []changesetMoneyList `json:"in"`
}

// changesetMoneyList names a list whose items carry money in the unit's
// field. With Key, only an item whose Key field is one of Codes does. None
// names, by code, the words for an item that the record does not hold.
// Baselines names, by code, the money field of the same record that stands
// in for an item that the record does not hold. With names, by code, the
// items that the system sets together with the item, such as a start date.
type changesetMoneyList struct {
	List      string              `json:"list"`
	Key       string              `json:"key"`
	Codes     []string            `json:"codes"`
	Labels    map[string]string   `json:"labels"`
	None      map[string]string   `json:"none"`
	Clear     string              `json:"clear"`
	Baselines map[string]string   `json:"baselines"`
	With      map[string][]string `json:"with"`
}

// changesetUnits is the preview form of the units of an operation, with the
// currency of each pack input filled in.
func changesetUnits(op *changesetOperation, inputs map[string]any) *jsObj {
	if op == nil || len(op.Units) == 0 {
		return nil
	}
	out := emptyJSObj()
	for _, field := range slices.Sorted(maps.Keys(op.Units)) {
		u := op.Units[field]
		entry := jsObjOf("unit", u.Unit)
		if c, ok := inputs[u.CurrencyInput].(string); ok && strings.TrimSpace(c) != "" {
			entry.set("currency", strings.ToUpper(strings.TrimSpace(c)))
		}
		if u.CurrencyField != "" {
			entry.set("currency_field", u.CurrencyField)
		}
		if u.UnitBy != nil {
			values := emptyJSObj()
			for _, k := range slices.Sorted(maps.Keys(u.UnitBy.Values)) {
				values.set(k, u.UnitBy.Values[k])
			}
			entry.set("unit_by", jsObjOf("field", u.UnitBy.Field, "values", values))
		}
		var lists []any
		for _, l := range u.In {
			if l.Key == "" {
				continue
			}
			labels := emptyJSObj()
			for _, k := range slices.Sorted(maps.Keys(l.Labels)) {
				labels.set(k, l.Labels[k])
			}
			codes := make([]any, len(l.Codes))
			for i, c := range l.Codes {
				codes[i] = c
			}
			entry := jsObjOf("list", l.List, "key", l.Key, "codes", codes, "labels", labels)
			if len(l.None) > 0 {
				none := emptyJSObj()
				for _, k := range slices.Sorted(maps.Keys(l.None)) {
					none.set(k, l.None[k])
				}
				entry.set("none", none)
			}
			if l.Clear != "" {
				entry.set("clear", l.Clear)
			}
			if len(l.With) > 0 {
				with := emptyJSObj()
				for _, code := range slices.Sorted(maps.Keys(l.With)) {
					with.set(code, jsValueOf(l.With[code]))
				}
				entry.set("with", with)
			}
			lists = append(lists, entry)
		}
		if len(lists) > 0 {
			entry.set("in", lists)
		}
		out.set(field, entry)
	}
	return out
}

const changeItemsMax = 3

// items writes the fields with a unit of each item of a list, such as the
// prices of a product.
func (f changeFormat) items(list []any) string {
	var out []string
	for _, item := range list {
		obj := asJSObj(item)
		if obj == nil {
			continue
		}
		row := changeFormat{units: f.units, after: obj}
		var labels, parts []string
		for _, k := range obj.ordered() {
			if jsGet(f.units, k) != nil {
				labels, parts = append(labels, plainWords(k)), append(parts, row.value(k, obj.vals[k]))
			}
		}
		if len(parts) > 1 {
			for i := range parts {
				parts[i] = labels[i] + " " + parts[i]
			}
		}
		if len(parts) > 0 {
			out = append(out, strings.Join(parts, ", "))
		}
	}
	if len(out) > changeItemsMax {
		out = append(out[:changeItemsMax], fmt.Sprintf("%d more", len(out)-changeItemsMax))
	}
	return strings.Join(out, "; ")
}

// changeFormat writes the values of one row with the units of its fields.
type changeFormat struct {
	units         *jsObj
	before, after any
}

func (f changeFormat) field(name string) string { return changeRowField(f.before, f.after, name) }

// changeRowField is a field of the record that core read, or of the after
// image when core read no value for it.
func changeRowField(before, after any, name string) string {
	for _, image := range []any{before, after} {
		if v := jsGet(image, name); v != nil {
			return strings.TrimSpace(jsValueString(v))
		}
	}
	return ""
}

// changeMoney writes an amount in its currency, with every decimal that
// two places would round away.
func changeMoney(n float64, currency string) string {
	text := displayMetricValue(&n, "currency", currency)
	digits := 2
	if f, ok := currencyFormat[currency]; ok {
		digits = f.digits
	}
	if _, frac, ok := strings.Cut(strconv.FormatFloat(math.Abs(n), 'f', -1, 64), "."); ok && len(frac) > 2 {
		text = strings.Replace(text, intlNumber(math.Abs(n), digits, 2), intlNumber(math.Abs(n), len(frac), len(frac)), 1)
	}
	return text
}

func (f changeFormat) value(key string, v any) string {
	if list, ok := v.([]any); ok && f.units != nil {
		return f.items(list)
	}
	u := asJSObj(jsGet(f.units, key))
	if text, ok := v.(string); ok && u != nil && jsStringOrEmpty(u.vals["unit"]) == "date" {
		if d, hasTime, ok := parseDate(strings.TrimSpace(text)); ok {
			return plainDate(d, hasTime)
		}
	}
	n, isNumber := orderNumber(v)
	if u == nil || !isNumber {
		return changeValue(v)
	}
	unit := jsStringOrEmpty(u.vals["unit"])
	if by := u.vals["unit_by"]; by != nil {
		if pick := jsStringOrEmpty(jsGet(jsGet(by, "values"), f.field(jsStringOrEmpty(jsGet(by, "field"))))); pick != "" {
			unit = pick
		}
	}
	switch unit {
	case "money":
		currency := jsStringOrEmpty(u.vals["currency"])
		if name := jsStringOrEmpty(u.vals["currency_field"]); name != "" {
			if c := f.field(name); c != "" {
				currency = strings.ToUpper(c)
			}
		}
		if currency != "" {
			return changeMoney(n, currency)
		}
	case "percent":
		return intlNumber(n, 0, 2) + "%"
	}
	return changeValue(v)
}

// plainDate writes a date as "20 January 2027", with the time when it is
// not midnight.
func plainDate(d time.Time, hasTime bool) string {
	if hasTime && (d.Hour() != 0 || d.Minute() != 0 || d.Second() != 0) {
		return d.Format("2 January 2006 at 15:04")
	}
	return d.Format("2 January 2006")
}

// sameFunc reports whether the value of a field in a change equals the
// stored value.
type sameFunc func(key string, was, now any) bool

func exactSame(_ string, was, now any) bool { return jsCanonicalEqual(was, now) }

// unitSame compares a value of a field as the check after a write does: by
// the unit of the field.
func unitSame(units *jsObj) sameFunc {
	return func(key string, was, now any) bool {
		return jsCanonicalEqual(was, now) || sameValue(was, now, unitKind(units, key))
	}
}

func unitKind(units *jsObj, key string) string {
	u := asJSObj(jsGet(units, key))
	if u == nil {
		return ""
	}
	switch unit := jsStringOrEmpty(u.vals["unit"]); {
	case unit == "date":
		return "date"
	case slices.Contains([]string{"money", "percent", "count"}, unit) || u.vals["unit_by"] != nil:
		return "number"
	}
	return ""
}

// rowDiffs lists the items of a row whose value differs from the stored
// value by the unit of their field.
func rowDiffs(before, after any, units *jsObj) []changeDiff {
	same := unitSame(units)
	return keyedDiffs(changeDiffs(before, after, same), units, same)
}

// changeDiffs lists the fields of after whose value differs from before.
func changeDiffs(before, after any, same sameFunc) []changeDiff {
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
		if was != nil && same(k, was, a.vals[k]) {
			continue
		}
		out = append(out, changeDiff{key: k, attr: plainWords(k), before: was, after: a.vals[k]})
	}
	return out
}

// keyedDiffs splits the change of a keyed list, such as a list of store
// attributes, into one change for each item that the body sets. The label
// of an item comes from the pack, and its value keeps the unit of its field.
// An item that the system sets with a changed item does not show.
func keyedDiffs(diffs []changeDiff, units *jsObj, same sameFunc) []changeDiff {
	var out []changeDiff
	for _, d := range diffs {
		items, isList := d.after.([]any)
		field, list := keyedList(units, d.key)
		if !isList || list == nil {
			out = append(out, d)
			continue
		}
		key := jsStringOrEmpty(list.vals["key"])
		codes, _ := list.vals["codes"].([]any)
		prior, _ := d.before.([]any)
		stored := func(code string) (any, bool) {
			for _, p := range prior {
				if jsValueString(jsGet(p, key)) == code {
					return jsGet(p, field), true
				}
			}
			return nil, false
		}
		name := func(code string) string {
			if slices.Contains(codes, any(code)) {
				return field
			}
			return code
		}
		changed := func(item any) bool {
			code := jsValueString(jsGet(item, key))
			was, found := stored(code)
			return !found || !same(name(code), was, jsGet(item, field))
		}
		companion := map[string]bool{}
		for _, item := range items {
			if !changed(item) {
				continue
			}
			with, _ := jsGet(list.vals["with"], jsValueString(jsGet(item, key))).([]any)
			for _, c := range with {
				companion[jsValueString(c)] = true
			}
		}
		for _, item := range items {
			code := jsValueString(jsGet(item, key))
			if code == "" || companion[code] || !changed(item) {
				continue
			}
			was, found := stored(code)
			now := jsGet(item, field)
			label := jsStringOrEmpty(jsGet(list.vals["labels"], code))
			if label == "" {
				label = plainWords(code)
			}
			clearable := jsStringOrEmpty(list.vals["clear"]) != ""
			missing := !found || was == nil
			out = append(out, changeDiff{key: name(code), attr: label, none: jsStringOrEmpty(jsGet(list.vals["none"], code)), before: was, after: now, missing: missing,
				cleared: clearable && !missing && emptyValue(now), noUndo: missing && !clearable})
		}
	}
	return out
}

func emptyValue(v any) bool {
	return v == nil || strings.TrimSpace(jsValueString(v)) == ""
}

func keyedList(units *jsObj, name string) (string, *jsObj) {
	if units == nil {
		return "", nil
	}
	for _, field := range units.ordered() {
		lists, _ := jsGet(units.vals[field], "in").([]any)
		for _, l := range lists {
			if o := asJSObj(l); o != nil && jsStringOrEmpty(o.vals["list"]) == name && jsStringOrEmpty(o.vals["key"]) != "" {
				return field, o
			}
		}
	}
	return "", nil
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

// changesetPartLabel is the record label of an operation that adds or
// removes a part of a record that core cannot read on its own, such as the
// special price of a product, or "".
func changesetPartLabel(op *changesetOperation) string {
	record := strings.TrimSpace(op.RecordLabel)
	if op.ReadPath != "" || record == plainWords(op.EntityType) {
		return ""
	}
	return record
}

// changeObject names what a create or a delete adds or removes: a part of a
// record, such as the special price of MARINA-CRN2001, or the record.
func changeObject(ref, entity, record string) string {
	if record != "" && record != entity {
		return "the " + record + " of " + ref
	}
	return "the " + entity + " " + ref
}

func changeRowSentence(ref, effect, entity, record string, diffs []changeDiff, f changeFormat) string {
	switch effect {
	case "create":
		return "Add " + changeObject(ref, entity, record) + "."
	case "delete":
		return "Remove " + changeObject(ref, entity, record) + "."
	}
	if len(diffs) == 1 && diffs[0].cleared {
		return fmt.Sprintf("Remove the %s of %s.", diffs[0].attr, ref)
	}
	if len(diffs) == 1 {
		d := diffs[0]
		from, to := f.value(d.key, d.before), f.value(d.key, d.after)
		if d.missing {
			from = d.absent()
		}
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
		from, to := f.value(d.key, d.before), f.value(d.key, d.after)
		if d.missing {
			from = d.absent()
		}
		if d.cleared {
			parts = append(parts, "remove the "+d.attr)
			continue
		}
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

func changeRestoreSentence(ref string, diffs []changeDiff, f changeFormat) string {
	text := "Restore " + ref
	if len(diffs) == 1 && diffs[0].cleared {
		return "Remove the " + diffs[0].attr + " of " + ref + "."
	}
	if len(diffs) == 1 {
		if to := f.value(diffs[0].key, diffs[0].after); to != "" {
			text = "Restore the " + diffs[0].attr + " of " + ref + " to " + to
		}
	} else if len(diffs) > 1 {
		parts := make([]string, len(diffs))
		for i, d := range diffs {
			parts[i] = d.attr
			if d.cleared {
				parts[i] = "remove the " + d.attr
				continue
			}
			if to := f.value(d.key, d.after); to != "" {
				parts[i] += " to " + to
			}
		}
		text += ": " + strings.Join(parts, "; ")
	}
	return text + "."
}

func changeDoneSentence(ref string, diffs []changeDiff, f changeFormat) string {
	if len(diffs) == 1 && diffs[0].cleared {
		return "OpenNeko removed the " + diffs[0].attr + " of " + ref + "."
	}
	if len(diffs) == 1 {
		if to := f.value(diffs[0].key, diffs[0].after); to != "" {
			return fmt.Sprintf("The %s of %s is now %s.", diffs[0].attr, ref, to)
		}
	}
	return "OpenNeko changed " + ref + "."
}

func changeHeadline(entity, record, effect string, rows int, diffs []changeDiff, undo bool) string {
	if record != "" && record != entity && (effect == "create" || effect == "delete") {
		entity = record
	}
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
	record := strings.TrimSpace(jsStringOrEmpty(preview.vals["record_label"]))
	undo := jsGet(payload, "inverse_of") != nil
	units := asJSObj(preview.vals["units"])
	f := approvalFacts{Lines: []string{}, Flags: []string{}, Plain: true}
	var first []changeDiff
	for i, row := range rows {
		ref := factValue(jsStringOrEmpty(jsGet(row, "entity_ref")))
		before, after := jsGet(row, "before"), jsGet(row, "after")
		diffs := rowDiffs(before, after, units)
		if i == 0 {
			first = diffs
		}
		if len(f.Lines) >= factLinesMax {
			continue
		}
		format := changeFormat{units, before, after}
		if undo && effect == "" && after != nil {
			f.Lines = append(f.Lines, changeRestoreSentence(ref, diffs, format))
		} else {
			f.Lines = append(f.Lines, changeRowSentence(ref, effect, entity, record, diffs, format))
		}
		if !undo && effect == "" {
			for _, d := range diffs {
				if d.noUndo {
					f.Lines = append(f.Lines, fmt.Sprintf("OpenNeko cannot undo the new %s of %s. A person must remove it.", d.attr, ref))
				}
			}
		}
	}
	if len(rows) > factLinesMax {
		f.Lines = append(f.Lines, fmt.Sprintf("%d more changes in the details", len(rows)-factLinesMax))
	}
	f.Headline = changeHeadline(entity, record, effect, len(rows), first, undo)
	return f, true
}

// changesetDoneMessage says in one sentence what an applied change did.
func changesetDoneMessage(op *changesetOperation, rows []changesetStoredRow, minimize bool, units *jsObj) string {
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
	if verb := map[string]string{"create": "added", "delete": "removed"}[op.Effect]; verb != "" {
		return "OpenNeko " + verb + " " + changeObject(ref, entity, changesetPartLabel(op)) + "."
	}
	after := changesetExpectedAfterImage(op, rows[0].after)
	before := changesetProjectBeforeImage(rows[0].before, after)
	return changeDoneSentence(ref, rowDiffs(before, after, units), changeFormat{units, before, after})
}

// handoffFacts is the card of a handoff. A person does the task in the
// other system, and OpenNeko changes nothing and sends nothing.
func handoffFacts(payload any, record string) (approvalFacts, bool) {
	kind := plainWords(jsStringOrEmpty(jsGet(payload, "handoff_kind")))
	draft := asJSObj(jsGet(payload, "draft"))
	if kind == "" || draft == nil || asJSObj(jsGet(payload, "evidence")) == nil {
		return approvalFacts{}, false
	}
	line := "A person does this task. OpenNeko changes nothing."
	if ref := factValue(jsStringOrEmpty(jsGet(payload, "entity_ref"))); ref != "" {
		if record = strings.TrimSpace(record); record != "" {
			ref = record + " " + ref
		}
		line = "A person does this task for " + ref + ". OpenNeko changes nothing."
	}
	f := approvalFacts{Headline: "Hand off the " + kind, Lines: []string{line}, Flags: []string{}, Plain: true, Handoff: true}
	if n, ok := orderNumber(draft.vals["amount"]); ok {
		amount := changeValue(draft.vals["amount"])
		if c := strings.ToUpper(strings.TrimSpace(jsStringOrEmpty(draft.vals["currency"]))); c != "" {
			amount = changeMoney(n, c)
		}
		f.Lines = append(f.Lines, "Amount: "+amount)
	}
	if reason := strings.TrimSpace(jsStringOrEmpty(draft.vals["reason"])); reason != "" {
		f.Lines = append(f.Lines, "Reason: "+factValue(reason))
	}
	return f, true
}
