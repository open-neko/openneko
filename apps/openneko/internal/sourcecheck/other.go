package sourcecheck

import (
	"context"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/gocql/gocql"
	"github.com/jackc/pgx/v5"
	_ "github.com/microsoft/go-mssqldb"
	go_ora "github.com/sijms/go-ora/v2"
	"github.com/snowflakedb/gosnowflake"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const SnowflakeHostSuffix = ".snowflakecomputing.com"

const (
	AuthPassword = "password"
	AuthKeyPair  = "key_pair"
)

// productNames holds the database types that the check signs in to with
// the type's own driver. The check of PostgreSQL and MySQL is in Check.
var productNames = map[string]string{
	"mssql": "SQL Server", "oracle": "Oracle", "mongodb": "MongoDB", "cassandra": "Cassandra",
	"clickhouse": "ClickHouse", "redshift": "Redshift", "snowflake": "Snowflake", "databricks": "Databricks",
}

var alwaysTLS = map[string]bool{"redshift": true, "snowflake": true, "databricks": true}

// Types is each database type that a source can have, in the order of the form.
var Types = []string{"postgres", "mysql", "mariadb", "mssql", "oracle", "snowflake", "redshift", "databricks",
	"clickhouse", "mongodb", "cassandra"}

// DefaultPort is the port of kind when the source names none; 0 for an unknown kind.
func DefaultPort(kind string) float64 { return defaultPorts[strings.ToLower(strings.TrimSpace(kind))] }

// SnowflakeAccount is the account name in a Snowflake host name.
func SnowflakeAccount(host string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	account := strings.TrimSuffix(h, SnowflakeHostSuffix)
	if account == h || account == "" || strings.ContainsAny(account, "/@:? ") {
		return "", errors.New("Enter the Snowflake account host, for example acme-xy12345" + SnowflakeHostSuffix + ".")
	}
	return account, nil
}

// SnowflakeKey reads a PKCS#8 RSA private key as DeepORG reads it.
func SnowflakeKey(pemText, passphrase string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(pemText)))
	if block == nil {
		return nil, errors.New("The saved secret is not a private key in PEM form. Save the whole key file, with its BEGIN and END lines.")
	}
	der := block.Bytes
	//nolint:staticcheck // DeepORG reads an encrypted key the same way.
	if x509.IsEncryptedPEMBlock(block) {
		if passphrase == "" {
			return nil, errors.New("The private key is encrypted. Save its passphrase as a second secret and select it.")
		}
		//nolint:staticcheck
		plain, err := x509.DecryptPEMBlock(block, []byte(passphrase))
		if err != nil {
			return nil, errors.New("The passphrase does not open the private key.")
		}
		der = plain
	}
	key, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, errors.New("The private key is not in PKCS#8 form. Convert it with: openssl pkcs8 -topk8 -nocrypt.")
	}
	rsaKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("The private key is not an RSA key. Snowflake needs an RSA key.")
	}
	return rsaKey, nil
}

func pingSQL(ctx context.Context, db *sql.DB, query string) (string, error) {
	defer db.Close()
	var version sql.NullString
	if err := db.QueryRowContext(ctx, query).Scan(&version); err != nil {
		return "", err
	}
	return strings.TrimSpace(strings.SplitN(version.String, "\n", 2)[0]), nil
}

// loginOther signs in to a database of kind and returns its version text.
func loginOther(ctx context.Context, kind, address string, port float64, in Input, d time.Duration) (string, error) {
	host := strings.TrimSpace(in.Host)
	database, user := strings.TrimSpace(in.Database), strings.TrimSpace(in.User)
	hostPort := net.JoinHostPort(address, portText(port))
	seconds := fmt.Sprintf("%d", int(d.Seconds()))
	switch kind {
	case "mssql":
		q := url.Values{"database": {database}, "dial timeout": {seconds}, "connection timeout": {seconds},
			"app name": {"openneko-source-check"}}
		if in.Encrypt != nil {
			q.Set("encrypt", map[bool]string{true: "true", false: "disable"}[*in.Encrypt])
		}
		if in.TrustServerCertificate {
			q.Set("trustservercertificate", "true")
		} else {
			q.Set("hostnameincertificate", host)
		}
		u := url.URL{Scheme: "sqlserver", User: url.UserPassword(user, in.Password), Host: hostPort, RawQuery: q.Encode()}
		db, err := sql.Open("sqlserver", u.String())
		if err != nil {
			return "", err
		}
		return pingSQL(ctx, db, "SELECT @@VERSION")
	case "oracle":
		db, err := sql.Open("oracle", go_ora.BuildUrl(address, int(port), database, user, in.Password,
			map[string]string{"CONNECTION TIMEOUT": seconds}))
		if err != nil {
			return "", err
		}
		return pingSQL(ctx, db, "SELECT 'Oracle' FROM dual")
	case "clickhouse":
		opts := &clickhouse.Options{Addr: []string{hostPort}, DialTimeout: d,
			Auth: clickhouse.Auth{Database: database, Username: user, Password: in.Password}}
		if in.EnableTLS {
			opts.TLS = &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
		}
		version, err := pingSQL(ctx, clickhouse.OpenDB(opts), "SELECT version()")
		return "ClickHouse " + version, err
	case "redshift":
		cfg, err := pgx.ParseConfig("")
		if err != nil {
			return "", err
		}
		cfg.Host, cfg.Port, cfg.Database, cfg.User, cfg.Password = address, uint16(port), database, user, in.Password
		cfg.TLSConfig, cfg.Fallbacks, cfg.ConnectTimeout = &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}, nil, d
		cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
		conn, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			return "", err
		}
		defer conn.Close(context.Background())
		var version string
		if err := conn.QueryRow(ctx, "select version()").Scan(&version); err != nil {
			return "", err
		}
		if i := strings.Index(version, "Redshift"); i >= 0 {
			version = version[i:]
		}
		return version, nil
	case "snowflake":
		account, err := SnowflakeAccount(host)
		if err != nil {
			return "", err
		}
		cfg := gosnowflake.Config{Account: account, User: user, Database: database, Schema: strings.TrimSpace(in.Schema),
			Warehouse: strings.TrimSpace(in.Warehouse), Role: strings.TrimSpace(in.Role),
			LoginTimeout: d, RequestTimeout: 2 * d, Application: "openneko-source-check"}
		if in.Auth == AuthKeyPair {
			key, err := SnowflakeKey(in.Password, in.Passphrase)
			if err != nil {
				return "", err
			}
			cfg.Authenticator, cfg.PrivateKey = gosnowflake.AuthTypeJwt, key
		} else {
			cfg.Password = in.Password
		}
		version, err := pingSQL(ctx, sql.OpenDB(gosnowflake.NewConnector(gosnowflake.SnowflakeDriver{}, cfg)), "SELECT CURRENT_VERSION()")
		return "Snowflake " + version, err
	case "mongodb":
		u := url.URL{Scheme: "mongodb", User: url.UserPassword(user, in.Password), Host: hostPort}
		opts := options.Client().ApplyURI(u.String()).SetServerSelectionTimeout(d).SetConnectTimeout(d).SetAppName("openneko-source-check")
		if in.EnableTLS {
			opts.SetTLSConfig(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
		}
		client, err := mongo.Connect(opts)
		if err != nil {
			return "", err
		}
		defer client.Disconnect(context.Background())
		if err := client.Ping(ctx, nil); err != nil {
			return "", err
		}
		var info struct {
			Version string `bson:"version"`
		}
		if err := client.Database(database).RunCommand(ctx, map[string]any{"buildInfo": 1}).Decode(&info); err != nil {
			return "", err
		}
		return "MongoDB " + info.Version, nil
	case "cassandra":
		cluster := gocql.NewCluster(address)
		cluster.Port, cluster.Keyspace = int(port), database
		cluster.Timeout, cluster.ConnectTimeout = d, d
		cluster.DisableInitialHostLookup, cluster.NumConns = true, 1
		cluster.Authenticator = gocql.PasswordAuthenticator{Username: user, Password: in.Password}
		if in.EnableTLS {
			cluster.SslOpts = &gocql.SslOptions{Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}}
		}
		session, err := cluster.CreateSession()
		if err != nil {
			return "", err
		}
		defer session.Close()
		var version string
		if err := session.Query("SELECT release_version FROM system.local").WithContext(ctx).Scan(&version); err != nil {
			return "", err
		}
		return "Cassandra " + version, nil
	case "databricks":
		warehouse := strings.TrimSpace(in.Warehouse)
		if warehouse == "" {
			return "", errors.New("Enter the SQL warehouse ID first.")
		}
		target := url.URL{Scheme: "https", Host: net.JoinHostPort(host, portText(port)), Path: "/api/2.0/sql/warehouses/" + warehouse}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+in.Password)
		client := &http.Client{Timeout: 2 * d, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := client.Do(req)
		if err != nil {
			return "", err
		}
		res.Body.Close()
		switch {
		case res.StatusCode == http.StatusOK:
			return "Databricks", nil
		case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
			return "", errors.New("Databricks refuses the access token, or the token has no right to use this SQL warehouse")
		case res.StatusCode == http.StatusNotFound:
			return "", fmt.Errorf("Databricks has no SQL warehouse with the ID %s", warehouse)
		}
		return "", fmt.Errorf("Databricks answers with HTTP %d", res.StatusCode)
	}
	return "", fmt.Errorf("no sign-in for %s", kind)
}

// checkOther finishes the check of a type that has no grant check: TLS by
// type, a sign-in, and the two steps that it does not do.
func checkOther(ctx context.Context, kind, address string, port float64, in Input, d time.Duration, res *Result) []Finding {
	name := productNames[kind]
	var findings []Finding
	switch {
	case alwaysTLS[kind]:
		findings = append(findings, Finding{Step: "tls", Status: "ok", Message: name + " uses TLS for each connection."})
	case in.EnableTLS || (kind == "mssql" && (in.Encrypt == nil || *in.Encrypt)):
		findings = append(findings, Finding{Step: "tls", Status: "ok", Message: "The sign-in uses TLS."})
	default:
		findings = append(findings, Finding{Step: "tls", Status: "warn", Message: "TLS is off for this source. The login and the data cross the network unencrypted."})
	}
	if in.Password == "" {
		return append(findings, Finding{Step: "login", Status: "fail", Field: "secretRef", Message: PasswordRequired})
	}
	loginCtx, cancel := context.WithTimeout(ctx, 4*d)
	defer cancel()
	version, err := loginOther(loginCtx, kind, address, port, in, 2*d)
	if err != nil {
		text := errorText(err)
		if timedOut(err) || errors.Is(err, context.DeadlineExceeded) {
			text = "no answer in time"
		}
		return append(findings, Finding{Step: "login", Status: "fail", Field: "secretRef",
			Message: fmt.Sprintf("%s cannot sign in to %s: %s. Check the login, the saved secret and the database name.", res.User, name, text)})
	}
	if version == "" {
		version = name
	}
	res.Version = version
	return append(findings,
		Finding{Step: "login", Status: "ok", Message: fmt.Sprintf("%s signs in to %s.", res.User, version)},
		Finding{Step: "schema", Status: "skip", Message: fmt.Sprintf("OpenNeko does not list %s tables in this check. Table access shows them after you add the source.", name)},
		Finding{Step: "read_only", Status: "skip", Message: "OpenNeko did not check the rights of this login. DeepORG blocks each change to a database source. Use a read-only login."})
}
