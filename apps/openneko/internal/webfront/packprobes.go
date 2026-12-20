package webfront

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/open-neko/neko/apps/openneko/internal/packs"
)

// packProbeClient checks each address after DNS, at connect time. It
// always refuses link-local (cloud metadata), multicast and unspecified
// addresses. It refuses loopback and private addresses unless the request's
// context allows them; see withPackPrivateHosts.
var packProbeClient = guardedContextClient(func(ctx context.Context, ip net.IP) error {
	return packAddressRefused(ip, packPrivateHostsAllowed(ctx))
})

var cloudMetadataV6 = net.ParseIP("fd00:ec2::254")

func packAddressRefused(ip net.IP, allowPrivate bool) error {
	if v4 := ip.To4(); v4 != nil && v4[0] == 0 || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || ip.Equal(cloudMetadataV6) {
		return errors.New("OpenNeko does not check a link-local, multicast or unspecified address " + ip.String())
	}
	if !allowPrivate && (ip.IsLoopback() || ip.IsPrivate() || sharedAddressSpace.Contains(ip)) {
		return errors.New("OpenNeko does not reach the local or private address " + ip.String() + " that the pack sets. An admin can type a local address in the pack settings.")
	}
	return nil
}

type packPrivateHostsKey struct{}

// withPackPrivateHosts lets the requests of ctx reach a loopback or private
// address. Allow it only for an address that an admin typed.
func withPackPrivateHosts(ctx context.Context, allowed bool) context.Context {
	return context.WithValue(ctx, packPrivateHostsKey{}, allowed)
}

func packPrivateHostsAllowed(ctx context.Context) bool {
	allowed, _ := ctx.Value(packPrivateHostsKey{}).(bool)
	return allowed
}

var packNumericHost = regexp.MustCompile(`(?i)^(0x[0-9a-f]*|[0-9]+)(\.(0x[0-9a-f]*|[0-9]+))*\.?$`)

var packMetadataHosts = []string{"metadata", "metadata.google.internal", "metadata.goog", "instance-data", "instance-data.ec2.internal"}

// packServiceAddressRefused applies the rule of packAddressRefused to the
// host of an API source's base URL before core writes it into DeepORG.
func packServiceAddressRefused(base *url.URL, allowPrivate bool) error {
	return packHostRefused(base.Hostname(), allowPrivate)
}

// packHostRefused applies the rule of packAddressRefused to a host as
// written.
func packHostRefused(host string, allowPrivate bool) error {
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]")), ".")
	if slices.Contains(packMetadataHosts, host) {
		return errors.New("OpenNeko does not connect a pack to the cloud metadata address " + host)
	}
	if ip := net.ParseIP(host); ip != nil {
		return packAddressRefused(ip, allowPrivate)
	}
	if packNumericHost.MatchString(host) {
		return errors.New("write the address " + host + " of the pack's service as a name or as four numbers with dots")
	}
	if !allowPrivate && (host == "localhost" || strings.HasSuffix(host, ".localhost")) {
		return errors.New("OpenNeko does not reach the local or private address " + host + " that the pack sets. An admin can type a local address in the pack settings.")
	}
	return nil
}

func (a *API) lookupHost() func(context.Context, string, string) ([]netip.Addr, error) {
	if a.Resolver != nil {
		return a.Resolver.LookupNetIP
	}
	return net.DefaultResolver.LookupNetIP
}

// packSourceHostsResolved resolves the host of each API and database source
// of a pack and refuses it when any address breaks the rule of
// packAddressRefused. A host that does not resolve passes only when an
// admin typed the whole host.
func packSourceHostsResolved(ctx context.Context, lookup func(context.Context, string, string) ([]netip.Addr, error), bundle *packs.Bundle, inputs map[string]any, secrets map[string]string, bindings map[string]string) error {
	secrets = packTemplateSecrets(bundle, secrets)
	for _, art := range bundle.Artifacts {
		if art.Kind != packs.KindSource || bindings[art.Key] != "" {
			continue
		}
		authored := art.Record()
		resolved, err := packValue(authored, inputs, secrets)
		if err != nil {
			return err
		}
		source, _ := resolved.(map[string]any)
		host, allowPrivate := "", false
		switch source["kind"] {
		case "database":
			host, allowPrivate = packString(source["host"]), packHostFromAdmin(bundle, authored, "host", inputs)
		case "api":
			base, err := url.Parse(packString(source["base_url"]))
			if err != nil {
				continue
			}
			host, allowPrivate = base.Hostname(), packHostFromAdmin(bundle, authored, "base_url", inputs)
		}
		host = strings.Trim(strings.TrimSpace(host), "[]")
		if host == "" || net.ParseIP(host) != nil {
			continue
		}
		addrs, err := lookup(ctx, "ip", host)
		if err != nil {
			if allowPrivate {
				continue
			}
			return fmt.Errorf("OpenNeko cannot find the address %s of the pack source %s. Check the address in the pack settings, then install again.", host, packString(source["name"]))
		}
		for _, addr := range addrs {
			if err := packAddressRefused(net.IP(addr.Unmap().AsSlice()), allowPrivate); err != nil {
				return fmt.Errorf("the host %s of the pack source %s: %w", host, packString(source["name"]), err)
			}
		}
	}
	return nil
}

var packWholeHostInput = regexp.MustCompile(`^\{\{\s*([^{}\s]+)\s*\}\}(/.*)?$`)

// packHostFromAdmin reports whether a person typed the whole host of a
// source field, such as the scheme and host of the base_url of an API
// source: one input gives them, the pack gives the input no default, no list
// of values and no discovery, no probe sets it, and saved holds a value for
// it.
func packHostFromAdmin(bundle *packs.Bundle, source map[string]any, field string, saved map[string]any) bool {
	m := packWholeHostInput.FindStringSubmatch(strings.TrimSpace(packString(source[field])))
	if m == nil {
		return false
	}
	key := m[1]
	if value, _ := saved[key].(string); strings.TrimSpace(value) == "" {
		return false
	}
	if bundle.Probes != nil {
		for _, probe := range bundle.Probes.Probes {
			if probe.Input == key || probe.Discover != nil && slices.Contains(slices.Collect(maps.Values(probe.Discover.Inputs)), key) {
				return false
			}
		}
	}
	for _, in := range bundle.Manifest.Inputs {
		if in.Key == key {
			return in.Default == nil && in.Values == nil && (in.Discover == nil || !*in.Discover)
		}
	}
	return false
}

type packProbeResult struct {
	outputs  map[string]any
	remember []string
	tables   map[string][]string
	gates    map[string]*packGateResult
	soft     map[string]string
}

type packGateResult struct {
	overall string
	parts   map[string]string
}

type packProbeRun struct {
	bundle  *packs.Bundle
	inputs  *jsObj
	secrets map[string]string
	client  *http.Client
	conns   map[string]*sql.Conn
	closers []func()
	result  *packProbeResult
}

// packTemplateSecrets gives each optional secret that has no value an empty
// value, so a template that names it resolves.
func packTemplateSecrets(bundle *packs.Bundle, values map[string]string) map[string]string {
	out := maps.Clone(values)
	if out == nil {
		out = map[string]string{}
	}
	for _, s := range bundle.Manifest.Secrets {
		if _, ok := out[s.Key]; !ok && !s.Required {
			out[s.Key] = ""
		}
	}
	return out
}

// runPackProbes opens each database source that declares allowed tables,
// runs the declared probes in order, and then the gates. A probe can set
// pack inputs, so inputs changes.
func runPackProbes(ctx context.Context, bundle *packs.Bundle, inputs *jsObj, secretValues map[string]string, client *http.Client) (*packProbeResult, error) {
	run := &packProbeRun{bundle: bundle, inputs: inputs, secrets: packTemplateSecrets(bundle, secretValues), client: client,
		conns: map[string]*sql.Conn{}, result: &packProbeResult{outputs: map[string]any{}, tables: map[string][]string{},
			gates: map[string]*packGateResult{}, soft: map[string]string{}}}
	defer func() {
		for i := len(run.closers) - 1; i >= 0; i-- {
			run.closers[i]()
		}
	}()
	for _, art := range bundle.Artifacts {
		if art.Kind == packs.KindSource && packSourceLimitsOf(art.Record()) != nil {
			if _, err := run.conn(ctx, packString(art.Record()["name"])); err != nil {
				return nil, err
			}
		}
	}
	if bundle.Probes == nil {
		return run.result, nil
	}
	for _, probe := range bundle.Probes.Probes {
		if err := run.probe(ctx, probe); err != nil {
			return nil, err
		}
	}
	for _, gate := range bundle.Probes.Gates {
		result, err := run.gate(ctx, gate)
		if err != nil {
			return nil, err
		}
		run.result.gates[gate.Name] = result
	}
	return run.result, nil
}

func (r *packProbeRun) plainInputs() map[string]any {
	plain, _ := plainJSON(r.inputs).(map[string]any)
	if plain == nil {
		plain = map[string]any{}
	}
	return plain
}

func (r *packProbeRun) source(name string) map[string]any {
	for _, art := range r.bundle.Artifacts {
		if art.Kind == packs.KindSource && packString(art.Record()["name"]) == name {
			return art.Record()
		}
	}
	return nil
}

// field resolves one templated field of a source with the current inputs.
func (r *packProbeRun) field(source map[string]any, key string) (any, error) {
	v, ok := source[key]
	if !ok {
		return nil, nil
	}
	return packValue(v, r.plainInputs(), r.secrets)
}

func (r *packProbeRun) text(source map[string]any, key string) (string, error) {
	v, err := r.field(source, key)
	if v == nil || err != nil {
		return "", err
	}
	return jsValueString(v), nil
}

func (r *packProbeRun) conn(ctx context.Context, name string) (*sql.Conn, error) {
	if c, ok := r.conns[name]; ok {
		return c, nil
	}
	source := r.source(name)
	if source == nil || source["kind"] != "database" {
		return nil, fmt.Errorf("source %s is not a database source of the pack", name)
	}
	if kind, _ := r.text(source, "type"); kind != "" && kind != "mysql" && kind != "mariadb" {
		return nil, errors.New("OpenNeko checks MySQL and MariaDB databases only")
	}
	values := map[string]string{}
	for _, k := range []string{"host", "port", "dbname", "user", "password"} {
		v, err := r.text(source, k)
		if err != nil {
			return nil, err
		}
		values[k] = v
	}
	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd, cfg.DBName = values["user"], values["password"], values["dbname"]
	cfg.Net, cfg.Addr = "tcp", net.JoinHostPort(values["host"], values["port"])
	cfg.Timeout = 10 * time.Second
	cfg.ParseTime, cfg.Loc = true, time.UTC
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	r.closers = append(r.closers, func() { db.Close() })
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	r.closers = append(r.closers, func() { conn.Close() })
	if _, err := conn.ExecContext(ctx, "SET SESSION TRANSACTION READ ONLY"); err != nil {
		return nil, err
	}
	tables, err := sqlColumn(ctx, conn, "SELECT table_name FROM information_schema.tables WHERE table_schema = ? ORDER BY table_name", values["dbname"])
	if err != nil {
		return nil, err
	}
	r.conns[name], r.result.tables[name] = conn, tables
	return conn, nil
}

func (r *packProbeRun) message(probe packs.Probe, key, fallback string, vars map[string]any) error {
	text, ok := probe.Messages[key]
	if !ok {
		text = fallback
	}
	return errors.New(r.render(text, vars))
}

// render fills {{name}} from vars, then the outputs, then the inputs. A list
// becomes its items joined with commas.
func (r *packProbeRun) render(text string, vars map[string]any) string {
	return renderProbeText(text, vars, r.result.outputs, r.plainInputs())
}

func renderProbeText(text string, scopes ...map[string]any) string {
	return packInlineTemplate.ReplaceAllStringFunc(text, func(m string) string {
		key := strings.TrimSpace(m[2 : len(m)-2])
		for _, scope := range scopes {
			if v, ok := scope[key]; ok {
				return probeValueText(v)
			}
		}
		return m
	})
}

func probeValueText(v any) string {
	switch t := v.(type) {
	case []any:
		parts := make([]string, len(t))
		for i, item := range t {
			parts[i] = probeValueText(item)
		}
		return strings.Join(parts, ", ")
	case nil:
		return ""
	case string:
		return t
	}
	return fmt.Sprint(v)
}

func (r *packProbeRun) probe(ctx context.Context, probe packs.Probe) error {
	if probe.HTTP != nil {
		return r.httpProbe(ctx, probe)
	}
	conn, err := r.conn(ctx, probe.Source)
	if err != nil {
		return err
	}
	switch probe.Builtin {
	case "read_only_grants":
		grants, err := sqlColumn(ctx, conn, "SHOW GRANTS FOR CURRENT_USER()")
		if err != nil {
			return err
		}
		return checkReadOnlyGrants(grants)
	case "database_version":
		var version sql.NullString
		if err := conn.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
			return err
		}
		if !version.Valid {
			return errors.New("the database did not report its version")
		}
		kind, err := supportedDatabase(version.String, r.bundle.Manifest.Compatibility.Databases)
		if err != nil {
			return err
		}
		r.result.outputs["databaseType"], r.result.outputs["databaseVersion"] = kind, version.String
		if probe.Input != "" {
			r.inputs.set(probe.Input, kind)
		}
		return nil
	case "table_prefix":
		configured := ""
		if probe.Input != "" {
			configured = jsValueString(nullishOr(r.inputs.vals[probe.Input], ""))
		}
		prefix, err := detectTablePrefix(r.result.tables[probe.Source], configured, probe)
		if err != nil {
			return err
		}
		if probe.Input != "" {
			r.inputs.set(probe.Input, prefix)
		}
		return nil
	}
	return r.sqlProbe(ctx, conn, probe)
}

func (r *packProbeRun) sqlProbe(ctx context.Context, conn *sql.Conn, probe packs.Probe) error {
	if err := packs.CheckProbeStatement(probe.SQL, packs.ProbeLimitsOf(r.source(probe.Source))); err != nil {
		return err
	}
	prefix, err := r.text(r.source(probe.Source), "table_prefix")
	if err != nil {
		return err
	}
	statement, err := packs.ProbeTables(probe.SQL, prefix)
	if err != nil {
		return err
	}
	args := make([]any, len(probe.Params))
	for i, key := range probe.Params {
		args[i] = strings.TrimSpace(jsValueString(nullishOr(r.inputs.vals[key], "")))
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rows, err := sqlRows(ctx, conn, statement, args...)
	if err != nil {
		return err
	}
	if d := probe.Discover; d != nil {
		found := map[string]any{}
		for _, row := range rows {
			if input, ok := d.Inputs[probeValueText(row[d.Key])]; ok {
				found[input] = row[d.Value]
			}
		}
		for _, input := range slices.Sorted(maps.Values(d.Inputs)) {
			r.inputs.set(input, nullishOr(r.inputs.vals[input], found[input]))
		}
	}
	switch probe.Expect {
	case "rows":
		if len(rows) == 0 {
			return r.message(probe, "empty", "The check "+probe.ID+" found no data.", nil)
		}
	case "recent":
		fresh := false
		if len(rows) > 0 {
			for _, v := range rows[0] {
				if t, ok := v.(time.Time); ok {
					fresh = time.Since(t) <= time.Duration(probe.WithinSeconds)*time.Second
				}
			}
		}
		if probe.Soft != nil {
			r.result.soft[probe.ID] = "ready"
			if !fresh {
				r.result.soft[probe.ID] = probe.Soft.Reason
			}
		} else if !fresh {
			return r.message(probe, "stale", "The check "+probe.ID+" found no recent work.", nil)
		}
	}
	for name, from := range probe.Outputs {
		if from == "rows" {
			list := make([]any, len(rows))
			for i, row := range rows {
				list[i] = row
			}
			r.result.outputs[name] = list
			continue
		}
		list := []any{}
		for _, row := range rows {
			list = append(list, row[from])
		}
		r.result.outputs[name] = list
	}
	return nil
}

// apiTarget is the base address and the auth header of an API source.
func (r *packProbeRun) apiTarget(name string) (*url.URL, http.Header, error) {
	source := r.source(name)
	if source == nil || source["kind"] != "api" {
		return nil, nil, fmt.Errorf("source %s is not an API source of the pack", name)
	}
	base, err := r.text(source, "base_url")
	if err != nil {
		return nil, nil, err
	}
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, nil, fmt.Errorf("source %s needs an HTTP(S) address without credentials", name)
	}
	header := http.Header{}
	auth, err := r.field(source, "auth")
	if err != nil {
		return nil, nil, err
	}
	if a, ok := auth.(map[string]any); ok {
		switch {
		case a["type"] == "bearer" && packString(a["token"]) != "":
			header.Set("Authorization", "Bearer "+packString(a["token"]))
		case a["type"] == "api_key" && packString(a["key_value"]) != "" && cmpOr(packString(a["key_in"]), "header") == "header":
			header.Set(packString(a["key_name"]), packString(a["key_value"]))
		}
	}
	return u, header, nil
}

func (r *packProbeRun) path(template string) string {
	plain := r.plainInputs()
	return packInlineTemplate.ReplaceAllStringFunc(template, func(m string) string {
		return encodeURIComponent(jsValueString(plain[strings.TrimSpace(m[2:len(m)-2])]))
	})
}

func (r *packProbeRun) httpProbe(ctx context.Context, probe packs.Probe) error {
	base, header, err := r.apiTarget(probe.Source)
	if err != nil {
		return err
	}
	if !probe.HTTP.Auth {
		header = http.Header{}
	}
	ctx = withPackPrivateHosts(ctx, packHostFromAdmin(r.bundle, r.source(probe.Source), "base_url", r.inputs.vals))
	status, body, err := probeGet(ctx, r.client, base.String()+r.path(probe.HTTP.Path), header)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return r.message(probe, "status", "The check "+probe.ID+" failed: HTTP {{status}}", map[string]any{"status": status})
	}
	value := any(status)
	if probe.Match != "" {
		match := regexp.MustCompile(probe.Match).FindString(string(body))
		if match == "" || len(match) > probeMatchLimit {
			return r.message(probe, "match", "The check "+probe.ID+" got an unexpected reply.", nil)
		}
		if renamed, ok := probe.Rename[match]; ok {
			match = renamed
		}
		value = match
	}
	if probe.Output != "" {
		r.result.outputs[probe.Output] = value
		if probe.Remember {
			r.result.remember = append(r.result.remember, probe.Output)
		}
	}
	return nil
}

// probeGet follows a redirect only to the same host, to its "www." form, or
// to a loopback address that the server names for itself. The last case asks
// the first address again with the loopback host as the Host header.
func probeGet(ctx context.Context, client *http.Client, endpoint string, header http.Header) (int, []byte, error) {
	get := func(target, host string) (*http.Response, []byte, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, nil, err
		}
		req.Header = header.Clone()
		if host != "" {
			req.Host = host
		}
		c := *client
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		res, err := c.Do(req)
		if err != nil {
			return nil, nil, err
		}
		defer res.Body.Close()
		body, err := io.ReadAll(io.LimitReader(res.Body, 64*1024))
		return res, body, err
	}
	first, err := url.Parse(endpoint)
	if err != nil {
		return 0, nil, err
	}
	current := first
	res, body, err := get(endpoint, "")
	for hops := 0; err == nil && hops < 5; hops++ {
		location := res.Header.Get("Location")
		if res.StatusCode < 300 || res.StatusCode >= 400 || location == "" {
			break
		}
		next, perr := current.Parse(location)
		if perr != nil {
			return 0, nil, perr
		}
		if !isLoopbackHostname(first.Hostname()) && isLoopbackHostname(next.Hostname()) {
			res, body, err = get(endpoint, next.Host)
			break
		}
		if !sameProbeHost(first.Hostname(), next.Hostname()) {
			return 0, nil, fmt.Errorf("the address %s sent the check to another address, %s; use the final address in the pack settings", first.Host, next.Host)
		}
		current = next
		res, body, err = get(next.String(), "")
	}
	if err != nil {
		return 0, nil, err
	}
	return res.StatusCode, body, nil
}

func sameProbeHost(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return a == b || "www."+a == b || a == "www."+b
}

func (r *packProbeRun) gate(ctx context.Context, gate packs.Gate) (*packGateResult, error) {
	base, header, err := r.apiTarget(gate.Source)
	if err != nil {
		return nil, err
	}
	out := &packGateResult{parts: map[string]string{}}
	authorized := len(header) > 0
	ctx = withPackPrivateHosts(ctx, packHostFromAdmin(r.bundle, r.source(gate.Source), "base_url", r.inputs.vals))
	for _, part := range gate.Parts {
		switch {
		case part.EnabledInput != "" && !packTruthy(r.inputs.vals[part.EnabledInput]):
			out.parts[part.Name] = cmpOr(gate.Disabled, "disabled")
		case !authorized:
			out.parts[part.Name] = gate.MissingAuth
		default:
			status, _, err := probeGet(ctx, r.client, base.String()+r.path(gate.Base)+part.Path, header)
			out.parts[part.Name] = gateReason(gate, status, err)
		}
	}
	out.overall = "ready"
	if !authorized {
		out.overall = gate.MissingAuth
		return out, nil
	}
	for _, reason := range gate.Overall {
		for _, part := range gate.Parts {
			if out.parts[part.Name] == reason {
				out.overall = reason
				return out, nil
			}
		}
	}
	for _, part := range gate.Parts {
		if reason := out.parts[part.Name]; reason != "ready" && reason != cmpOr(gate.Disabled, "disabled") {
			out.overall = reason
			break
		}
	}
	return out, nil
}

func gateReason(gate packs.Gate, status int, err error) string {
	if err != nil {
		return gate.Unreachable
	}
	code := strconv.Itoa(status)
	if reason, ok := gate.Reasons[code]; ok {
		return reason
	}
	for _, s := range gate.ReadyStatus {
		if s == code || len(s) == 3 && strings.HasSuffix(s, "xx") && s[0] == code[0] {
			return "ready"
		}
	}
	return gate.Otherwise
}

var (
	grantLine      = regexp.MustCompile(`(?i)^GRANT\s+(.+?)\s+ON\s+`)
	grantOption    = regexp.MustCompile(`(?i)WITH\s+GRANT\s+OPTION`)
	allPrivileges  = regexp.MustCompile(`(?i)ALL PRIVILEGES`)
	versionNumbers = regexp.MustCompile(`^(\d+)\.(\d+)`)
	databaseNames  = map[string]string{"mariadb": "MariaDB", "mysql": "MySQL", "postgres": "PostgreSQL"}
)

// checkReadOnlyGrants reads the lines of SHOW GRANTS.
func checkReadOnlyGrants(grants []string) error {
	allowed := []string{"SELECT", "SHOW VIEW", "USAGE"}
	for _, grant := range grants {
		if grantOption.MatchString(grant) {
			return errors.New("analytics account must not have GRANT OPTION")
		}
		var unexpected []string
		if m := grantLine.FindStringSubmatch(grant); m != nil {
			for _, p := range strings.Split(m[1], ",") {
				if p = strings.ToUpper(strings.TrimSpace(p)); p != "" && !slices.Contains(allowed, p) {
					unexpected = append(unexpected, p)
				}
			}
		}
		if len(unexpected) > 0 || allPrivileges.MatchString(grant) {
			list := strings.Join(unexpected, ", ")
			if list == "" {
				list = "ALL PRIVILEGES"
			}
			return fmt.Errorf("analytics account is not read-only (unexpected grants: %s)", list)
		}
	}
	return nil
}

type packDatabaseCompat = []struct {
	Engine   string `json:"engine"`
	Versions string `json:"versions"`
}

// supportedDatabase checks a MySQL or MariaDB version against the lowest
// version that the manifest's compatibility list gives for the engine.
func supportedDatabase(version string, compat packDatabaseCompat) (string, error) {
	var names []string
	for _, c := range compat {
		if c.Engine != "postgres" {
			names = append(names, databaseNames[c.Engine])
		}
	}
	m := versionNumbers.FindStringSubmatch(strings.TrimSpace(version))
	if m == nil {
		return "", fmt.Errorf("could not parse %s version %s", strings.Join(names, "/"), jsStringify(version, false))
	}
	engine := "mysql"
	if strings.Contains(strings.ToLower(version), "mariadb") {
		engine = "mariadb"
	}
	for _, c := range compat {
		if c.Engine != engine {
			continue
		}
		lowest := ""
		for _, part := range strings.Fields(c.Versions) {
			if v, ok := strings.CutPrefix(part, ">="); ok {
				lowest = v
			}
		}
		if lowest == "" {
			return engine, nil
		}
		want := versionNumbers.FindStringSubmatch(lowest)
		if want == nil {
			return "", fmt.Errorf("the pack gives an invalid %s version: %s", databaseNames[engine], c.Versions)
		}
		major, _ := strconv.Atoi(m[1])
		minor, _ := strconv.Atoi(m[2])
		wantMajor, _ := strconv.Atoi(want[1])
		wantMinor, _ := strconv.Atoi(want[2])
		if major > wantMajor || major == wantMajor && minor >= wantMinor {
			return engine, nil
		}
		return "", fmt.Errorf("%s %s+ is required; found %s", databaseNames[engine], lowest, version)
	}
	return "", fmt.Errorf("%s is not supported; found %s", databaseNames[engine], version)
}

var tablePrefixText = regexp.MustCompile(`^[A-Za-z0-9_]*$`)

// detectTablePrefix finds the one prefix for which every required table
// exists. With no configured prefix, each table that ends in the detect
// table gives a candidate.
func detectTablePrefix(tableNames []string, configured string, probe packs.Probe) (string, error) {
	fail := func(key, fallback string, vars map[string]any) error {
		text, ok := probe.Messages[key]
		if !ok {
			text = fallback
		}
		return errors.New(renderProbeText(text, vars))
	}
	if !tablePrefixText.MatchString(configured) {
		return "", fail("invalid", "The table prefix may contain letters, numbers, and underscores only.", nil)
	}
	candidates := []string{configured}
	if configured == "" {
		candidates = nil
		for _, name := range tableNames {
			if prefix, ok := strings.CutSuffix(name, probe.Detect); ok && !slices.Contains(candidates, prefix) {
				candidates = append(candidates, prefix)
			}
		}
	}
	var valid []string
	for _, prefix := range candidates {
		if !slices.ContainsFunc(probe.Tables, func(t string) bool { return !slices.Contains(tableNames, prefix+t) }) {
			valid = append(valid, prefix)
		}
	}
	switch len(valid) {
	case 0:
		return "", fail("missing", "Required tables are missing, or the table prefix is wrong.", nil)
	case 1:
		return valid[0], nil
	}
	shown := make([]any, len(valid))
	for i, v := range valid {
		shown[i] = cmpOr(v, "<empty>")
	}
	return "", fail("several", "Several table prefixes fit: {{prefixes}}", map[string]any{"prefixes": shown})
}

func sqlColumn(ctx context.Context, conn *sql.Conn, query string, args ...any) ([]string, error) {
	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v sql.NullString
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v.String)
	}
	return out, rows.Err()
}

// sqlRows reads rows as maps by column name. Integer and decimal columns
// become numbers; other byte values become text.
const (
	probeRowLimit   = 1000
	probeByteLimit  = 1 << 20
	probeMatchLimit = 200
)

func sqlRows(ctx context.Context, conn *sql.Conn, query string, args ...any) ([]map[string]any, error) {
	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	types, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	size := 0
	for rows.Next() {
		if len(out) == probeRowLimit {
			return nil, fmt.Errorf("the check returned more than %d rows", probeRowLimit)
		}
		values := make([]any, len(types))
		pointers := make([]any, len(types))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		row := map[string]any{}
		for i, t := range types {
			if b, ok := values[i].([]byte); ok {
				size += len(b)
			}
			row[t.Name()] = sqlValue(values[i], t.DatabaseTypeName())
		}
		if size > probeByteLimit {
			return nil, errors.New("the check returned too much data")
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func sqlValue(v any, kind string) any {
	b, ok := v.([]byte)
	if !ok {
		return v
	}
	text := string(b)
	switch {
	case strings.Contains(kind, "INT"):
		if n, err := strconv.ParseInt(text, 10, 64); err == nil {
			return n
		}
	case kind == "DECIMAL" || kind == "FLOAT" || kind == "DOUBLE":
		if n, err := strconv.ParseFloat(text, 64); err == nil {
			return n
		}
	}
	return text
}

// runPackCanaries runs the declared canaries through DeepORG as the service
// user. A "rows" canary must return a list at its path; a "refused" canary
// must get a GraphQL error.
func (a *API) runPackCanaries(ctx context.Context, probes *packs.Probes, endpoint, orgID string) error {
	if probes == nil {
		return nil
	}
	for _, c := range probes.Canaries {
		if _, err := readPackQuery(c.Query); err != nil {
			return err
		}
		data, err := a.packServiceQuery(ctx, endpoint, orgID, "pack-health", c.Query, nil, false)
		var gqlErr graphqlErrors
		refused := errors.As(err, &gqlErr)
		if err != nil && !refused {
			return err
		}
		if c.Expect == "refused" {
			if !refused {
				return errors.New(c.Fail)
			}
			continue
		}
		if refused {
			return fmt.Errorf("%s: %s", c.Fail, gqlErr)
		}
		if _, ok := jsGet(data, c.Path).([]any); !ok {
			return fmt.Errorf("%s: %s result unavailable", c.Fail, c.Path)
		}
	}
	return nil
}

// packArtifactGate is the gate that an artifact depends on, with the part
// that an action names. A source depends on its own gate; a spec depends on
// the gate of the source that uses it; an action depends on the gate that
// its readiness capability names.
func packArtifactGate(bundle *packs.Bundle, art packs.Artifact) (gate *packs.Gate, part string, uses bool) {
	probes := bundle.Probes
	if probes == nil {
		return nil, "", false
	}
	switch art.Kind {
	case packs.KindSource:
		if g := probes.GateFor(art.TargetRef); g != nil {
			return g, "", true
		}
	case packs.KindSpec:
		for i, g := range probes.Gates {
			for _, s := range bundle.Artifacts {
				if s.Kind == packs.KindSource && s.TargetRef == g.Source && slices.Contains(packSourceSpecs(s.Record()), art.Path) {
					return &probes.Gates[i], "", true
				}
			}
		}
	case packs.KindAction:
		value := art.Record()
		readiness, _ := value["readiness"].(map[string]any)
		adapter, _ := value["adapter"].(map[string]any)
		for i, g := range probes.Gates {
			if packString(readiness["capability"]) == g.Name {
				return &probes.Gates[i], packStringOr(readiness["domain"]), packStringOr(adapter["source"]) == g.Source
			}
		}
	}
	return nil, "", false
}

// packArtifactReadiness is the readiness of an artifact and its reason
// "gate:part:reason". An artifact outside every gate is ready with no reason.
func packArtifactReadiness(bundle *packs.Bundle, art packs.Artifact, result *packProbeResult) (string, any) {
	gate, part, uses := packArtifactGate(bundle, art)
	if gate == nil {
		return "ready", nil
	}
	reason := "ready"
	if uses {
		reason = gateResultReason(gate, part, result, "undefined")
	}
	readiness := "ready"
	if reason != "ready" {
		readiness = "blocked"
	}
	return readiness, gate.Name + ":" + cmpOr(part, gate.Name) + ":" + reason
}

// packActionReason is the readiness reason of an action definition.
func packActionReason(bundle *packs.Bundle, art packs.Artifact, result *packProbeResult) string {
	adapter, _ := art.Record()["adapter"].(map[string]any)
	if adapter["kind"] == "graphjin_api_operation" || packStringOr(adapter["source"]) == "" {
		return "ready"
	}
	gate, part, uses := packArtifactGate(bundle, art)
	if gate == nil || !uses || result == nil {
		return "unsupported_adapter"
	}
	return gateResultReason(gate, part, result, "")
}

func gateResultReason(gate *packs.Gate, part string, result *packProbeResult, unknownPart string) string {
	g := result.gates[gate.Name]
	if g == nil {
		return "unsupported_adapter"
	}
	if part == "" {
		return g.overall
	}
	if reason, ok := g.parts[part]; ok {
		return reason
	}
	if unknownPart != "" {
		return unknownPart
	}
	return g.overall
}

// packSourceSpecs lists the spec paths that an API source uses.
func packSourceSpecs(source map[string]any) []string {
	var out []string
	if s := packString(source["openapi"]); s != "" {
		out = append(out, s)
	}
	extra, _ := source["extra_specs"].([]any)
	for _, e := range extra {
		if m, ok := e.(map[string]any); ok {
			out = append(out, packString(m["openapi"]))
		}
	}
	return out
}
