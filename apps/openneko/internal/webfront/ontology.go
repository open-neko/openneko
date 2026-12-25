package webfront

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	ontologyOverviewMaxRunes = 3000
	ontologySearchHits       = 8
	ontologyMatchesMaxRunes  = 6000
	ontologyWholeMaxRunes    = 40_000
	ontologySaveMax          = 20
	ontologySample           = 50
	// A relationship is checked when at least this share of the sampled
	// values of one side exists on the other side.
	ontologyMatchShare = 0.9
)

type ontologyItem struct {
	Kind    string         `json:"kind"`
	Name    string         `json:"name"`
	Aliases []string       `json:"aliases,omitempty"`
	Meaning string         `json:"meaning"`
	Detail  map[string]any `json:"detail,omitempty"`
	Basis   string         `json:"how_we_know"`
}

var ontologyBasisWords = map[string]string{"checked": "checked on the data", "person": "said by a person", "guess": "a guess"}

// ontologyOn is the switch of the company. A company with no row has the
// ontology on.
func (a *API) ontologyOn(ctx context.Context, orgID string) (bool, error) {
	on := true
	err := noRows(a.DB.QueryRow(ctx, `select enabled from ontology_settings where org_id = $1`, orgID).Scan(&on))
	return on, err
}

func (a *API) setOntology(ctx context.Context, orgID string, on bool) error {
	_, err := a.DB.Exec(ctx, `insert into ontology_settings (org_id, enabled) values ($1, $2)
		on conflict (org_id) do update set enabled = excluded.enabled, updated_at = now()`, orgID, on)
	return err
}

func firstSentence(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if i := strings.Index(text, ". "); i > 0 {
		return text[:i+1]
	}
	return text
}

// ontologyOverview is the short text that starts each run: what the company
// does, then each concept and each metric in one line. It is empty when the
// ontology is off.
func (a *API) ontologyOverview(ctx context.Context, orgID string) (string, error) {
	on, err := a.ontologyOn(ctx, orgID)
	if err != nil || !on {
		return "", err
	}
	rows, err := a.DB.Query(ctx, `select kind, name, meaning, coalesce(detail->>'table', '') from ontology_item
		where org_id = $1 and kind <> 'relationship' order by kind, lower(name)`, orgID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var company string
	var concepts, metrics []string
	for rows.Next() {
		var kind, name, meaning, table string
		if err := rows.Scan(&kind, &name, &meaning, &table); err != nil {
			return "", err
		}
		switch kind {
		case "company":
			company = strings.Join(strings.Fields(meaning), " ")
		case "concept":
			line := "- " + name
			if table != "" {
				line += " (" + table + ")"
			}
			concepts = append(concepts, line+": "+firstSentence(meaning))
		case "metric":
			metrics = append(metrics, "- "+name+": "+firstSentence(meaning))
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	var parts []string
	if company != "" {
		parts = append(parts, company)
	}
	if len(concepts) > 0 {
		parts = append(parts, "Concepts:\n"+strings.Join(concepts, "\n"))
	}
	if len(metrics) > 0 {
		parts = append(parts, "Metrics:\n"+strings.Join(metrics, "\n"))
	}
	text := strings.Join(parts, "\n\n")
	if text == "" {
		return "(The ontology holds no item yet.)", nil
	}
	if r := []rune(text); len(r) > ontologyOverviewMaxRunes {
		cut := string(r[:ontologyOverviewMaxRunes])
		if i := strings.LastIndex(cut, "\n"); i > 0 {
			cut = cut[:i]
		}
		text = cut + "\n(The search gives the other items.)"
	}
	return text, nil
}

func scanOntologyItems(rows pgx.Rows) ([]ontologyItem, error) {
	defer rows.Close()
	items := []ontologyItem{}
	for rows.Next() {
		var it ontologyItem
		var detail []byte
		if err := rows.Scan(&it.Kind, &it.Name, &it.Aliases, &it.Meaning, &detail, &it.Basis); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(detail, &it.Detail)
		it.Basis = ontologyBasisWords[it.Basis]
		items = append(items, it)
	}
	return items, rows.Err()
}

var ontologyWord = regexp.MustCompile(`[\p{L}\p{N}_]+`)

const ontologyItemColumns = `kind, name, aliases, meaning, detail, basis`

func itemKey(it ontologyItem) string { return it.Kind + "\x00" + strings.ToLower(it.Name) }

// ontologyStopWords say how a request is asked or for which period, not
// what it is about.
var ontologyStopWords = map[string]bool{"a": true, "an": true, "and": true, "are": true, "as": true, "at": true, "be": true, "by": true,
	"for": true, "from": true, "has": true, "have": true, "how": true, "i": true, "in": true, "into": true, "is": true, "it": true,
	"of": true, "on": true, "or": true, "our": true, "please": true, "show": true, "that": true, "the": true, "their": true,
	"this": true, "to": true, "use": true, "with": true, "you": true, "what": true, "which": true, "me": true, "give": true,
	"we": true, "us": true, "did": true, "do": true, "does": true, "was": true, "were": true, "many": true, "much": true, "most": true, "number": true,
	"data": true, "over": true, "per": true, "compare": true, "compared": true, "latest": true, "last": true, "recent": true,
	"previous": true, "preceding": true, "prior": true, "day": true, "week": true, "month": true, "quarter": true, "year": true}

var ontologyCamel = regexp.MustCompile(`([a-z0-9])([A-Z])`)

// ontologyTerms are the words of a text that the ranking compares: lower
// case, an identifier split into its words, a plural as its singular.
func ontologyTerms(text string) []string {
	var out []string
	for _, w := range ontologyWord.FindAllString(strings.ToLower(strings.ReplaceAll(ontologyCamel.ReplaceAllString(text, "$1 $2"), "_", " ")), -1) {
		if ontologyStopWords[w] {
			continue
		}
		switch {
		case len(w) > 4 && strings.HasSuffix(w, "ies"):
			w = strings.TrimSuffix(w, "ies") + "y"
		case len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us"):
			w = strings.TrimSuffix(w, "s")
		}
		if len([]rune(w)) > 1 && !ontologyStopWords[w] && strings.Trim(w, "0123456789") != "" {
			out = append(out, w)
		}
	}
	return out
}

const (
	ontologyMinCoverage = 0.08
	ontologyMargin      = 0.15
)

// rankOntology orders the items by how well they hold the words of the
// query. A word that few items hold counts more, and a word in a name
// counts double. It gives no item when the words do not tell the items
// apart: a weak hint misleads more than no hint. A sure caller gets the
// best items whatever the margin.
func rankOntology(items []ontologyItem, query string, sure bool) []ontologyItem {
	frequency := make([]map[string]float64, len(items))
	holders := map[string]int{}
	for i, it := range items {
		tf := map[string]float64{}
		add := func(text string, weight float64) {
			for _, term := range ontologyTerms(text) {
				tf[term] += weight
			}
		}
		add(it.Name, 2)
		add(strings.Join(it.Aliases, " "), 2)
		add(it.Meaning, 1)
		for key, value := range it.Detail {
			switch v := value.(type) {
			case string:
				if key != "query" {
					add(v, 1)
				}
			case map[string]any:
				for column, meaning := range v {
					text, _ := meaning.(string)
					add(column+" "+text, 1)
				}
			}
		}
		frequency[i] = tf
		for term := range tf {
			holders[term]++
		}
	}
	weight := map[string]float64{}
	total := 0.0
	for _, term := range ontologyTerms(query) {
		if _, seen := weight[term]; !seen && holders[term] > 0 {
			weight[term] = math.Log(1 + float64(len(items))/float64(holders[term]))
			total += weight[term]
		}
	}
	if total == 0 {
		return nil
	}
	type scored struct {
		item          ontologyItem
		raw, coverage float64
	}
	var hits []scored
	for i, tf := range frequency {
		var hit scored
		for term, w := range weight {
			if n := tf[term]; n > 0 {
				hit.raw += w * n / (n + 1)
				hit.coverage += w / total
			}
		}
		if hit.raw > 0 {
			hit.item = items[i]
			hits = append(hits, hit)
		}
	}
	if len(hits) == 0 {
		return nil
	}
	slices.SortStableFunc(hits, func(a, b scored) int {
		return cmp.Or(cmp.Compare(b.raw, a.raw), cmp.Compare(strings.ToLower(a.item.Name), strings.ToLower(b.item.Name)))
	})
	if !sure {
		near := 0
		for _, hit := range hits {
			if (hits[0].raw-hit.raw)/hits[0].raw < ontologyMargin {
				near++
			}
		}
		if hits[0].coverage < ontologyMinCoverage || (len(items) > 1 && near == len(items)) {
			return nil
		}
	}
	out := make([]ontologyItem, 0, ontologySearchHits)
	for _, hit := range hits[:min(len(hits), ontologySearchHits)] {
		out = append(out, hit.item)
	}
	return out
}

// searchOntology gives the full items that fit the words, best first, then
// the relationships of the tables of the concepts it found. Code ranks the
// items; it needs no model call and no embedding service.
func (a *API) searchOntology(ctx context.Context, orgID, query string, sure bool) ([]ontologyItem, error) {
	rows, err := a.DB.Query(ctx, `select `+ontologyItemColumns+` from ontology_item
		where org_id = $1 and kind <> 'company' order by lower(name), kind`, orgID)
	if err != nil {
		return nil, err
	}
	all, err := scanOntologyItems(rows)
	if err != nil {
		return nil, err
	}
	items := rankOntology(all, query, sure)
	if items == nil {
		return []ontologyItem{}, nil
	}
	seen := map[string]bool{}
	tables := map[string]bool{}
	for _, it := range items {
		seen[itemKey(it)] = true
		if t, _ := it.Detail["table"].(string); it.Kind == "concept" && t != "" {
			tables[t] = true
		}
	}
	links := 0
	for _, it := range all {
		from, _ := it.Detail["from_table"].(string)
		to, _ := it.Detail["to_table"].(string)
		if it.Kind == "relationship" && !seen[itemKey(it)] && (tables[from] || tables[to]) && links < 20 {
			seen[itemKey(it)] = true
			items = append(items, it)
			links++
		}
	}
	return items, nil
}

// itemLine writes one item as the text that a prompt holds.
func itemLine(it ontologyItem) string {
	str := func(key string) string { v, _ := it.Detail[key].(string); return v }
	var b strings.Builder
	b.WriteString("- [" + it.Kind + "] " + it.Name)
	if len(it.Aliases) > 0 {
		b.WriteString(" (also: " + strings.Join(it.Aliases, ", ") + ")")
	}
	switch it.Kind {
	case "relationship":
		b.WriteString(": " + str("from_table") + "." + str("from_column") + " -> " + str("to_table") + "." + str("to_column"))
	default:
		if t := str("table"); t != "" {
			b.WriteString(", table " + t)
		}
	}
	b.WriteString(". " + strings.Join(strings.Fields(it.Meaning), " "))
	if columns, _ := it.Detail["columns"].(map[string]any); len(columns) > 0 {
		names := slices.Sorted(maps.Keys(columns))
		for i, name := range names {
			meaning, _ := columns[name].(string)
			names[i] = name + " = " + strings.Join(strings.Fields(meaning), " ")
		}
		b.WriteString(" Columns: " + strings.Join(names, "; ") + ".")
	}
	if c := str("calculation"); c != "" {
		b.WriteString(" Calculation: " + strings.Join(strings.Fields(c), " "))
	}
	if q := str("query"); q != "" {
		b.WriteString(" Query: " + strings.Join(strings.Fields(q), " "))
	}
	return b.String() + " (" + it.Basis + ")"
}

// ontologyForRequest is what a run starts with. A whole ontology that fits
// ontologyWholeMaxRunes goes in full, so no item depends on a search. A
// larger one gives its overview and the full items that fit the request. It
// is empty when the ontology is off.
func (a *API) ontologyForRequest(ctx context.Context, orgID, request string) (string, error) {
	overview, err := a.ontologyOverview(ctx, orgID)
	if err != nil || overview == "" {
		return overview, err
	}
	rows, err := a.DB.Query(ctx, `select `+ontologyItemColumns+` from ontology_item where org_id = $1
		order by array_position(array['company', 'concept', 'relationship', 'metric'], kind), lower(name)`, orgID)
	if err != nil {
		return "", err
	}
	all, err := scanOntologyItems(rows)
	if err != nil {
		return "", err
	}
	if len(all) == 0 {
		return overview, nil
	}
	var whole []string
	size := 0
	for _, it := range all {
		line := itemLine(it)
		if it.Kind == "company" {
			line = strings.Join(strings.Fields(it.Meaning), " ")
		}
		size += len([]rune(line)) + 1
		whole = append(whole, line)
	}
	if size <= ontologyWholeMaxRunes {
		return "This is the whole ontology.\n" + strings.Join(whole, "\n"), nil
	}
	if strings.TrimSpace(request) == "" {
		return overview, nil
	}
	items, err := a.searchOntology(ctx, orgID, request, false)
	if err != nil || len(items) == 0 {
		return overview, err
	}
	var lines []string
	size = 0
	for _, it := range items {
		line := itemLine(it)
		if size += len([]rune(line)); size > ontologyMatchesMaxRunes {
			break
		}
		lines = append(lines, line)
	}
	return overview + "\n\nThe items that fit this request, in full:\n" + strings.Join(lines, "\n"), nil
}

// ontologyData reads the data of the company through DeepORG with the
// service identity.
type ontologyData struct {
	endpoint string
	header   http.Header
}

func (a *API) ontologyData(ctx context.Context, orgID string) (*ontologyData, error) {
	var url, auth *string
	if err := noRows(a.DB.QueryRow(ctx, `select graphql_url, auth_mode from data_source where org_id = $1 and enabled
		order by is_default desc, created_at limit 1`, orgID).Scan(&url, &auth)); err != nil {
		return nil, err
	}
	endpoint := strings.TrimRight(strings.TrimSpace(deref(url)), "/")
	if endpoint == "" {
		return nil, nil
	}
	if !strings.HasSuffix(endpoint, "/api/v1/graphql") {
		endpoint += "/api/v1/graphql"
	}
	header := http.Header{"Content-Type": {"application/json"}, "X-Role": {"service"}}
	if deref(auth) == "jwt" {
		token, err := a.graphjinToken(orgID, "service", 300*time.Second)
		if err != nil {
			return nil, err
		}
		header.Set("Authorization", "Bearer "+token)
	}
	return &ontologyData{endpoint: endpoint, header: header}, nil
}

// ontologyQueryError is an answer of DeepORG that refuses the query. Other
// errors mean that DeepORG did not answer.
type ontologyQueryError struct{ message string }

func (e *ontologyQueryError) Error() string { return e.message }

func (d *ontologyData) query(ctx context.Context, query string) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	payload, _ := json.Marshal(map[string]string{"query": query})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header = d.header.Clone()
	res, err := graphjinClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var body struct {
		Data   map[string]any `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("DeepORG HTTP %d", res.StatusCode)
	}
	if len(body.Errors) > 0 {
		return nil, &ontologyQueryError{body.Errors[0].Message}
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, fmt.Errorf("DeepORG HTTP %d", res.StatusCode)
	}
	return body.Data, nil
}

func splitTable(table string) (schema, name string) {
	if i := strings.LastIndex(table, "."); i >= 0 {
		return table[:i], table[i+1:]
	}
	return "", table
}

func catalogList(data map[string]any, field string) []string {
	rows, _ := data["gj_catalog"].([]any)
	var out []string
	for _, r := range rows {
		row, _ := r.(map[string]any)
		if s, _ := row[field].(string); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// columns gives the columns of a table. The table name may hold its schema.
func (d *ontologyData) columns(ctx context.Context, table string) ([]string, error) {
	schema, name := splitTable(table)
	where := `{ kind: { eq: "column" } }, { table_name: { eq: ` + jsStringify(name, false) + ` } }`
	if schema != "" {
		where += `, { schema_name: { eq: ` + jsStringify(schema, false) + ` } }`
	}
	data, err := d.query(ctx, `query { gj_catalog(where: { and: [`+where+`] }, limit: 500) { column_name } }`)
	if err != nil {
		return nil, err
	}
	return catalogList(data, "column_name"), nil
}

// tablesLike gives the names of the tables that hold a word of the name.
func (d *ontologyData) tablesLike(ctx context.Context, table string) []string {
	_, name := splitTable(table)
	data, err := d.query(ctx, `query { gj_catalog(where: { kind: { eq: "table" } }, search: `+jsStringify(name, false)+`, limit: 12) { table_name } }`)
	if err != nil {
		return nil
	}
	return catalogList(data, "table_name")
}

type ontologyRefusal struct{ message string }

func (e *ontologyRefusal) Error() string { return e.message }

func refuseOntology(format string, args ...any) error {
	return &ontologyRefusal{fmt.Sprintf(format, args...)}
}

// checkColumns refuses a table or a column that the data does not hold, and
// says what the data holds.
func (d *ontologyData) checkColumns(ctx context.Context, table string, columns ...string) error {
	have, err := d.columns(ctx, table)
	if err != nil {
		return err
	}
	if len(have) == 0 {
		if like := d.tablesLike(ctx, table); len(like) > 0 {
			return refuseOntology("the data has no table %q. Tables with a similar name: %s", table, strings.Join(like, ", "))
		}
		return refuseOntology("the data has no table %q. Find the table in the data catalog", table)
	}
	for _, c := range columns {
		if !slices.Contains(have, c) {
			return refuseOntology("table %q has no column %q. Its columns: %s", table, c, strings.Join(have, ", "))
		}
	}
	return nil
}

func rowValues(data map[string]any, table, column string) []string {
	rows, _ := data[table].([]any)
	var out []string
	for _, r := range rows {
		row, _ := r.(map[string]any)
		if v := row[column]; v != nil {
			raw, _ := json.Marshal(v)
			if s := string(raw); !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// checkRelationship reads a sample of the values of the first side and
// counts how many of them the second side holds. It answers "checked" when
// enough values match, and "guess" when the data cannot say.
func (d *ontologyData) checkRelationship(ctx context.Context, fromTable, fromColumn, toTable, toColumn string) (string, error) {
	_, from := splitTable(fromTable)
	_, to := splitTable(toTable)
	for _, n := range []string{from, fromColumn, to, toColumn} {
		if !graphqlName.MatchString(n) {
			return "guess", nil
		}
	}
	data, err := d.query(ctx, fmt.Sprintf(`query { %s(limit: %d, distinct: [%s], where: { %s: { is_null: false } }) { %s } }`,
		from, ontologySample, fromColumn, fromColumn, fromColumn))
	var refused *ontologyQueryError
	if errors.As(err, &refused) {
		return "guess", nil
	}
	if err != nil {
		return "", err
	}
	values := rowValues(data, from, fromColumn)
	if len(values) == 0 {
		return "guess", nil
	}
	data, err = d.query(ctx, fmt.Sprintf(`query { %s(limit: %d, distinct: [%s], where: { %s: { in: [%s] } }) { %s } }`,
		to, ontologySample, toColumn, toColumn, strings.Join(values, ", "), toColumn))
	if errors.As(err, &refused) {
		return "guess", nil
	}
	if err != nil {
		return "", err
	}
	found := 0
	held := rowValues(data, to, toColumn)
	for _, v := range values {
		if slices.Contains(held, v) {
			found++
		}
	}
	if float64(found) < ontologyMatchShare*float64(len(values)) {
		return "", refuseOntology("%s.%s does not connect to %s.%s: of %d sampled values, %d exist on the other side",
			fromTable, fromColumn, toTable, toColumn, len(values), found)
	}
	return "checked", nil
}

var mutationQuery = regexp.MustCompile(`(?i)^\s*(mutation|subscription)\b`)

type ontologySave struct {
	Kind, Name, Meaning, Table, Calculation, Query string
	FromTable, FromColumn, ToTable, ToColumn       string
	Aliases                                        []string
	Columns                                        map[string]string
	HasAliases, FromPerson                         bool
}

func textArg(o *jsObj, name string) string { return strings.TrimSpace(stringArg(o, name)) }

func parseOntologySave(o *jsObj) ontologySave {
	s := ontologySave{Kind: textArg(o, "kind"), Name: textArg(o, "name"), Meaning: textArg(o, "meaning"),
		Table: textArg(o, "table"), Calculation: textArg(o, "calculation"), Query: textArg(o, "query"),
		FromTable: textArg(o, "from_table"), FromColumn: textArg(o, "from_column"),
		ToTable: textArg(o, "to_table"), ToColumn: textArg(o, "to_column"), FromPerson: stringArg(o, "source") == "person"}
	if list, ok := o.vals["aliases"].([]any); ok {
		s.HasAliases = true
		for _, v := range list {
			if t, _ := v.(string); strings.TrimSpace(t) != "" {
				s.Aliases = append(s.Aliases, strings.TrimSpace(t))
			}
		}
	}
	if list, ok := o.vals["columns"].([]any); ok {
		s.Columns = map[string]string{}
		for _, v := range list {
			if c, ok := v.(*jsObj); ok && textArg(c, "name") != "" {
				s.Columns[textArg(c, "name")] = textArg(c, "meaning")
			}
		}
	}
	return s
}

// saveOntologyItem adds an item or corrects the item with the same kind and
// name. A field that the save leaves out keeps its value. Code sets how we
// know the item: only a check on the data gives "checked".
func (a *API) saveOntologyItem(ctx context.Context, orgID string, data *ontologyData, s ontologySave) (ontologyItem, error) {
	if s.Kind == "company" {
		s.Name = "company"
	}
	var old ontologyItem
	var oldDetail []byte
	err := a.DB.QueryRow(ctx, `select meaning, aliases, detail from ontology_item where org_id = $1 and kind = $2 and lower(name) = lower($3)`,
		orgID, s.Kind, s.Name).Scan(&old.Meaning, &old.Aliases, &oldDetail)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ontologyItem{}, err
	}
	detail := map[string]any{}
	_ = json.Unmarshal(oldDetail, &detail)
	str := func(key string) string { v, _ := detail[key].(string); return v }
	put := func(key, value string) {
		if value != "" {
			detail[key] = value
		}
	}
	put("table", s.Table)
	put("calculation", s.Calculation)
	put("query", s.Query)
	put("from_table", s.FromTable)
	put("from_column", s.FromColumn)
	put("to_table", s.ToTable)
	put("to_column", s.ToColumn)
	if s.Columns != nil {
		columns, _ := detail["columns"].(map[string]any)
		if columns == nil {
			columns = map[string]any{}
		}
		for name, meaning := range s.Columns {
			columns[name] = meaning
		}
		detail["columns"] = columns
	}
	meaning := orDefault(s.Meaning, old.Meaning)
	if meaning == "" {
		return ontologyItem{}, refuseOntology("give the meaning of %q", s.Name)
	}
	aliases := old.Aliases
	if s.HasAliases {
		aliases = s.Aliases
	}
	if aliases == nil {
		aliases = []string{}
	}
	basis := "guess"
	needData := func() error {
		if data == nil {
			return refuseOntology("no data source is connected, so the item cannot be checked")
		}
		return nil
	}
	switch s.Kind {
	case "company":
	case "concept":
		if table := str("table"); table != "" {
			if err := needData(); err != nil {
				return ontologyItem{}, err
			}
			var names []string
			if columns, _ := detail["columns"].(map[string]any); columns != nil {
				for name := range columns {
					names = append(names, name)
				}
				slices.Sort(names)
			}
			if err := data.checkColumns(ctx, table, names...); err != nil {
				return ontologyItem{}, err
			}
			basis = "checked"
		}
	case "relationship":
		for _, key := range []string{"from_table", "from_column", "to_table", "to_column"} {
			if str(key) == "" {
				return ontologyItem{}, refuseOntology("a relationship needs from_table, from_column, to_table and to_column")
			}
		}
		if err := needData(); err != nil {
			return ontologyItem{}, err
		}
		if err := data.checkColumns(ctx, str("from_table"), str("from_column")); err != nil {
			return ontologyItem{}, err
		}
		if err := data.checkColumns(ctx, str("to_table"), str("to_column")); err != nil {
			return ontologyItem{}, err
		}
		if basis, err = data.checkRelationship(ctx, str("from_table"), str("from_column"), str("to_table"), str("to_column")); err != nil {
			return ontologyItem{}, err
		}
	case "metric":
		if str("calculation") == "" {
			return ontologyItem{}, refuseOntology("a metric needs its calculation")
		}
		if table := str("table"); table != "" {
			if err := needData(); err != nil {
				return ontologyItem{}, err
			}
			if err := data.checkColumns(ctx, table); err != nil {
				return ontologyItem{}, err
			}
		}
		if query := str("query"); query != "" {
			if mutationQuery.MatchString(query) {
				return ontologyItem{}, refuseOntology("the query of a metric only reads data")
			}
			if err := needData(); err != nil {
				return ontologyItem{}, err
			}
			if _, err := data.query(ctx, query); err != nil {
				var refused *ontologyQueryError
				if errors.As(err, &refused) {
					return ontologyItem{}, refuseOntology("the query of the metric fails: %s", refused.message)
				}
				return ontologyItem{}, err
			}
			basis = "checked"
		}
	default:
		return ontologyItem{}, refuseOntology("kind is company, concept, relationship or metric")
	}
	if s.FromPerson {
		basis = "person"
	}
	raw, _ := json.Marshal(detail)
	if _, err := a.DB.Exec(ctx, `insert into ontology_item (org_id, kind, name, aliases, meaning, detail, basis)
		values ($1, $2, $3, $4, $5, $6, $7)
		on conflict (org_id, kind, lower(name)) do update set aliases = excluded.aliases, meaning = excluded.meaning,
		  detail = excluded.detail, basis = excluded.basis, updated_at = now()`,
		orgID, s.Kind, s.Name, aliases, meaning, raw, basis); err != nil {
		return ontologyItem{}, err
	}
	return ontologyItem{Kind: s.Kind, Name: s.Name, Aliases: aliases, Meaning: meaning, Detail: detail, Basis: ontologyBasisWords[basis]}, nil
}

var ontologySaveShape = &zObj{fields: []zField{
	zRequired("items", &zArr{min: num(1), max: num(ontologySaveMax), elem: &zObj{fields: []zField{
		zRequired("kind", zEnum("", "company", "concept", "relationship", "metric")),
		zRequired("name", zText(1, 120)),
		zOptional("meaning", zText(1, 1200)),
		zOptional("aliases", &zArr{elem: zText(1, 120), max: num(12)}),
		zOptional("table", zText(1, 200)),
		zOptional("columns", &zArr{max: num(40), elem: &zObj{fields: []zField{
			zRequired("name", zText(1, 120)), zRequired("meaning", zText(1, 400))}}}),
		zOptional("from_table", zText(1, 200)),
		zOptional("from_column", zText(1, 120)),
		zOptional("to_table", zText(1, 200)),
		zOptional("to_column", zText(1, 120)),
		zOptional("calculation", zText(1, 1200)),
		zOptional("query", zText(1, 4000)),
		zOptional("source", zEnum("", "data", "person")),
	}}}),
}}

// ontologyTools are the tools of the ontology under one server name. A run
// that only reads gets the search alone.
func (a *API) ontologyTools(server, orgID string, readOnly bool) []toolDef {
	searchName, saveName := "search", "save_items"
	if server == "neko_bot" {
		searchName, saveName = "search_ontology", "save_ontology_items"
	}
	search := toolDef{server: server, name: searchName,
		description: "Find the concepts, relationships and metrics of the company by a word or a question.",
		props:       []toolProp{strProp("query", 2, 400, true)},
		call: func(ctx context.Context, args *jsObj) (toolResult, error) {
			items, err := a.searchOntology(ctx, orgID, stringArg(args, "query"), true)
			if err != nil {
				return toolResult{}, err
			}
			raw, _ := json.Marshal(map[string]any{"items": items})
			return toolResult{text: string(raw)}, nil
		}}
	if readOnly {
		return []toolDef{search}
	}
	save := toolDef{server: server, name: saveName, shape: ontologySaveShape,
		description: "Add or correct concepts, relationships and metrics of the company. An item with the same kind and name is corrected.",
		call: func(ctx context.Context, args *jsObj) (toolResult, error) {
			data, err := a.ontologyData(ctx, orgID)
			if err != nil {
				return toolResult{}, err
			}
			list, _ := args.vals["items"].([]any)
			results := make([]map[string]any, 0, len(list))
			for _, v := range list {
				o, _ := v.(*jsObj)
				if o == nil {
					continue
				}
				in := parseOntologySave(o)
				item, err := a.saveOntologyItem(ctx, orgID, data, in)
				var refused *ontologyRefusal
				switch {
				case errors.As(err, &refused):
					results = append(results, map[string]any{"kind": in.Kind, "name": in.Name, "saved": false, "reason": refused.message})
				case err != nil:
					return toolResult{}, err
				default:
					results = append(results, map[string]any{"kind": item.Kind, "name": item.Name, "saved": true, "how_we_know": item.Basis})
				}
			}
			raw, _ := json.Marshal(map[string]any{"items": results})
			return toolResult{text: string(raw)}, nil
		}}
	return []toolDef{search, save}
}

// ontologySection is the part of a prompt that holds the overview. A run
// that only reads gets no rule about saves.
func ontologySection(overview string, readOnly bool) string {
	if overview == "" {
		return ""
	}
	return section("ontology", "overview", overview, "save", pick(readOnly, "", "\n"+section("ontology_save")))
}
