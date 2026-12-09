package webfront

import (
	"regexp"

	"github.com/open-neko/neko/apps/openneko/internal/sourcecheck"
)

var databaseSourceTypes = sourcecheck.Types

var (
	secretNamePattern  = regexp.MustCompile(`^[A-Za-z0-9._-]*$`)
	sourceTableName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]*(\.[A-Za-z_][A-Za-z0-9_$]*)?$`)
	graphqlNamePattern = regexp.MustCompile(`^[_A-Za-z][_0-9A-Za-z]*$`)
)

func optionalText(max float64) *zStr { return &zStr{trim: true, max: num(max)} }

func tableNameList() zType {
	return &zArr{elem: &zStr{trim: true, pattern: sourceTableName, patternMsg: "a table name", max: num(128)}, max: num(500)}
}

func writeModes() *zStr { return zEnum("", "authenticated", "account", "owner", "admin", "blocked") }

var sourceConfigChangeShape = &zObj{fields: []zField{
	zRequired("action", zEnum("", "add_role", "set_source_access", "set_source_tables", "set_source_capabilities",
		"expose_api_operation", "enable_api_writes", "register_source")),
	zOptional("name", zText(1, 64)),
	zOptional("match", zText(1, 500)),
	zOptional("source", zText(1, 64)),
	zOptional("read", zEnum("", "public", "authenticated", "account", "owner", "admin", "blocked")),
	zOptional("write", writeModes()),
	zOptional("delete", writeModes()),
	zOptional("blockedTables", tableNameList()),
	zOptional("adminTables", tableNameList()),
	zOptional("openTables", tableNameList()),
	zOptional("apiWrite", zPrim("boolean")),
	zOptional("apiDelete", zPrim("boolean")),
	zOptional("spec", zText(1, 128)),
	zOptional("operation", zText(1, 200)),
	zOptional("exposeMutation", zPrim("boolean")),
	zOptional("allowedRoles", &zArr{elem: zEnum("", "admin", "member", "service", "user"), max: num(4)}),
	zOptional("exposeAs", &zStr{trim: true, pattern: graphqlNamePattern, patternMsg: "a GraphQL field name", max: num(120)}),
	zOptional("kind", zOneOrList{zEnum("", "database", "api", "file")}),
	zOptional("type", zOneOrList{zEnum("", databaseSourceTypes...)}),
	zOptional("host", optionalText(255)),
	zOptional("port", zIntRange(1, 65535)),
	zOptional("dbname", optionalText(128)),
	zOptional("user", optionalText(128)),
	zOptional("secretRef", &zStr{trim: true, max: num(128), pattern: secretNamePattern,
		patternMsg: "a secret name, not a value", lengthFirst: true}),
	zOptional("passphraseRef", &zStr{trim: true, max: num(128), pattern: secretNamePattern,
		patternMsg: "a secret name, not a value", lengthFirst: true}),
	zOptional("auth", zOneOrList{zEnum("", sourcecheck.AuthPassword, sourcecheck.AuthKeyPair)}),
	zOptional("schema", optionalText(128)),
	zOptional("warehouse", optionalText(128)),
	zOptional("role", optionalText(128)),
	zOptional("enableTls", zPrim("boolean")),
	zOptional("encrypt", zPrim("boolean")),
	zOptional("trustServerCertificate", zPrim("boolean")),
	zOptional("specAssetId", &zStr{uuid: true}),
	zOptional("authScheme", zOneOrList{zEnum("", apiAuthSchemes...)}),
	zOptional("keyName", &zStr{trim: true, max: num(128), pattern: apiKeyNamePattern, patternMsg: "a header or query name"}),
	zOptional("keyIn", zOneOrList{zEnum("", "header", "query")}),
	zOptional("backend", zOneOrList{zEnum("", "local", "s3", "gcs")}),
	zOptional("bucket", optionalText(255)),
	zOptional("prefix", optionalText(500)),
	zOptional("region", optionalText(100)),
	zOptional("endpoint", &zStr{url: true, max: num(1000)}),
	zOptional("publicBaseUrl", &zStr{url: true, max: num(1000)}),
	zOptional("presignTtl", optionalText(40)),
	zOptional("localFiles", &zObj{fields: []zField{
		zRequired("sourceName", zText(1, 64)),
		zRequired("ready", zLiteral(true)),
		zRequired("files", &zArr{min: num(1), max: num(500), elem: &zObj{fields: []zField{
			zRequired("name", zText(1, 128)),
			zRequired("size", zIntRange(1, 10*1024*1024)),
			zRequired("contentType", zText(1, 200)),
			zRequired("checksumSha256", &zStr{pattern: regexp.MustCompile(`^[a-f0-9]{64}$`)}),
		}}}),
		zRequired("totalSize", zIntRange(1, 100*1024*1024)),
	}}),
	zOptional("dataSourceId", &zStr{uuid: true}),
	intentField,
}}
