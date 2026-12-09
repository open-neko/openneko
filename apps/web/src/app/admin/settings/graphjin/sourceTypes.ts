export type SourceType = {
  value: string;
  label: string;
  port: string;
  host: string;
  hostLabel?: string;
  databaseLabel?: string;
  loginLabel?: string;
  secretLabel?: string;
  schema?: "optional" | "required";
  warehouse?: { label: string; required: boolean };
  role?: boolean;
  keyPair?: boolean;
  tls?: boolean;
  mssql?: boolean;
  fixedLogin?: string;
};

export const SOURCE_TYPES: SourceType[] = [
  { value: "postgres", label: "PostgreSQL", port: "5432", host: "db.internal" },
  { value: "mysql", label: "MySQL", port: "3306", host: "db.internal" },
  { value: "mariadb", label: "MariaDB", port: "3306", host: "db.internal" },
  { value: "mssql", label: "SQL Server", port: "1433", host: "db.internal", mssql: true },
  { value: "oracle", label: "Oracle", port: "1521", host: "db.internal", databaseLabel: "Service name" },
  {
    value: "snowflake",
    label: "Snowflake",
    port: "443",
    host: "acme-xy12345.snowflakecomputing.com",
    hostLabel: "Account host",
    schema: "optional",
    warehouse: { label: "Warehouse", required: false },
    role: true,
    keyPair: true,
  },
  { value: "redshift", label: "Redshift", port: "5439", host: "cluster.abc123.us-east-1.redshift.amazonaws.com" },
  {
    value: "databricks",
    label: "Databricks",
    port: "443",
    host: "dbc-a1b2c3d4-e5f6.cloud.databricks.com",
    hostLabel: "Workspace host",
    databaseLabel: "Catalog",
    secretLabel: "Select a saved access token",
    schema: "required",
    warehouse: { label: "SQL warehouse ID", required: true },
    fixedLogin: "token",
  },
  { value: "clickhouse", label: "ClickHouse", port: "9000", host: "db.internal", tls: true },
  { value: "mongodb", label: "MongoDB", port: "27017", host: "db.internal", tls: true },
  { value: "cassandra", label: "Cassandra", port: "9042", host: "db.internal", databaseLabel: "Keyspace", tls: true },
];

export function sourceType(value: string | undefined): SourceType {
  return SOURCE_TYPES.find((t) => t.value === value) ?? SOURCE_TYPES[0];
}
