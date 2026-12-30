# Authoring solution packs

A solution pack connects one business system to OpenNeko. This document tells
you how to write a pack by hand, check it, and install it. Read it from top to
bottom the first time. Later, use the [field reference](#field-reference) and
the [troubleshooting table](#troubleshooting).

For operator commands, see [INSTALL.md](INSTALL.md#solution-packs-and-skills)
and `openneko pack --help`. For code contributions, see
[CONTRIBUTING.md](CONTRIBUTING.md). The documentation site covers
[how to use a pack](https://openneko.app/docs/extend/packs/),
[pack authoring](https://openneko.app/docs/extend/pack-authoring/),
[pack actions](https://openneko.app/docs/extend/pack-actions/) and the
[pack reference](https://openneko.app/docs/extend/pack-reference/).

## Contents

1. [What a pack is](#what-a-pack-is)
2. [Examples and the pack check](#examples-and-the-pack-check)
3. [Folder layout](#folder-layout)
4. [The manifest](#the-manifest)
5. [Inputs and secrets](#inputs-and-secrets)
6. [Sources](#sources)
7. [Specs, relationships and saved queries](#specs-relationships-and-saved-queries)
8. [Skills, workflows, metrics and watchers](#skills-workflows-metrics-and-watchers)
9. [Actions and policies](#actions-and-policies)
10. [Change sets](#change-sets)
11. [Handoffs](#handoffs)
12. [Controls, caps and automatic rules](#controls-caps-and-automatic-rules)
13. [Probes, gates and canaries](#probes-gates-and-canaries)
14. [The management page](#the-management-page)
15. [Activity words](#activity-words)
16. [Connectors](#connectors)
17. [Channels](#channels)
18. [Outside service](#outside-service)
19. [Install, upgrade and removal](#install-upgrade-and-removal)
20. [Safety rules that core always applies](#safety-rules-that-core-always-applies)
21. [Worked example: bike rentals](#worked-example-bike-rentals)
22. [Test and contribute](#test-and-contribute)
23. [Field reference](#field-reference)
24. [Troubleshooting](#troubleshooting)

## What a pack is

A pack is a folder of configuration files. It tells OpenNeko how to read one
system, which changes the agent may propose, and which words a person reads.
A pack holds YAML, JSON, GraphQL and Markdown files only.

A pack can declare these things:

- **Sources**: the APIs and databases that the pack reads. DeepORG, the data
  engine of OpenNeko, serves them.
- **Saved queries, metrics and watchers**: fixed reads, numbers on a chart,
  and checks that start a workflow.
- **Workflows and skills**: instructions for the agent.
- **Actions and policies**: the writes that the agent may propose, and who
  approves them.
- **Change sets, handoffs and controls**: governed writes of many records,
  with undo, caps and automatic rules.
- **Probes, a management page and activity words**: install checks, an admin
  page, and the text of the activity list.

A pack is not code. Core runs no code from a pack. A pack cannot ship
executables, scripts, container images, UI components or HTML. When a
capability needs its own running code, such as a voice-call bridge, write an
**outside service** in its own repository. The service and OpenNeko connect
through three contracts:

1. OpenNeko calls the service through an approved pack action.
2. The service calls the OpenNeko door, `/api/v1/mcp`, with an access key of
   its pack.
3. The service sends signed events to `/api/v1/hooks/packs/<pack id>`.

See [Outside service](#outside-service).

Packs are untrusted configuration. Core checks every file at upload and again
at install. Core applies its own safety rules to every pack, and a pack
cannot turn them off. See
[Safety rules that core always applies](#safety-rules-that-core-always-applies).

## Examples and the pack check

### Examples

| Pack | What it shows |
| --- | --- |
| [Bike rentals](#worked-example-bike-rentals) | The worked example of this document: an API source, a change set with undo, a handoff, probes and a page |
| [Magento](packs/magento/pack.yaml) | The fullest pack: a database source with table limits, probes, change sets in six areas, controls and a page |
| [Resend](packs/resend/pack.yaml) | One API action with body checks, a locked sender, recipient targets and an idempotency header |
| [Slack](packs/slack/pack.yaml) | Body checks for a chat message |
| [Parallel web search](packs/parallel-search/pack.yaml) | An `api_key` source and an approval choice for the admin |
| [Shopify](packs/shopify/pack.yaml) | An API source whose address the admin types |
| [Google Workspace](packs/google-workspace/pack.yaml) | Personal OAuth connections and many REST actions |
| [Service door fixture](apps/openneko/internal/packs/testdata/service-door/pack.yaml) | The declaration of an outside service |

### The pack check

The pack check has two parts:

1. **The load check** reads the folder. It checks each file against its
   schema, the paths, the names and the references between files.
   `openneko pack upload` runs it.
2. **The review check** resolves the inputs and secrets. It checks the
   sources, the templates, the operations and the health check names.
   `openneko pack review` and `openneko pack install` run it.

A running OpenNeko runs both parts:

```sh
zip -r bike-rentals.zip bike-rentals
openneko pack upload bike-rentals.zip
openneko pack review bike-rentals --input rentals.base_url=https://api.bikes.example
```

In a checkout of this repository, run both parts with no server:

```sh
skills/pack-authoring/scripts/check-pack.sh path/to/bike-rentals \
  '{"rentals.base_url":"https://api.bikes.example"}'
```

The script needs Go. The JSON gives a value for each required input that has
no default. The script uses placeholder secret values.

The check proves structure and references. It does not prove that the real
system accepts the calls. Install the pack on a test OpenNeko and try each
action. See [Test and contribute](#test-and-contribute).

## Folder layout

The manifest names every path. OpenNeko reads only the paths that the
manifest names. The folder names below are a convention.

```text
bike-rentals/
├── pack.yaml                  manifest
├── README.md                  for people; OpenNeko does not read it
├── controls.yaml              change domains, caps, automatic rules, activity words
├── probes.yaml                install checks, gates and canaries
├── page.yaml                  management page
├── graphjin/
│   ├── sources.yaml           API and database sources
│   ├── relationships.yaml     joins between tables
│   ├── specs/rentals.yaml     OpenAPI spec of the API
│   └── queries/*.gql          saved queries
├── metrics/*.yaml
├── workflows/*.yaml
├── watchers/*.yaml
├── actions/*.yaml
├── policies/*.yaml
└── skills/bike-rentals-desk/SKILL.md
```

Follow these rules:

- Keep every path inside the pack folder. Use forward slashes.
- Use no symbolic links.
- Make each declared folder exist, also when it is empty. Leave out a folder
  that the pack does not use, and leave out its manifest entry.
- Give YAML files the extension `.yaml` or `.yml`. Give saved queries `.gql`
  or `.graphql`.
- Put only Markdown files in a skill folder. Each skill folder needs a
  `SKILL.md`.
- The folder name in an archive must equal `metadata.id`.

An upload archive is a ZIP of one top-level folder, at most 16 MiB. Its
files can be at most 64 MiB in total.

## The manifest

`pack.yaml` is the manifest. OpenNeko refuses a manifest with a field that it
does not know.

| Section | Required | What it holds |
| --- | --- | --- |
| `apiVersion` | yes | `openneko.app/v1` |
| `kind` | yes | `SolutionPack` |
| `metadata` | yes | `id`, `name`, `version`, `publisher`, `category` |
| `compatibility` | no | The database engines and versions that the pack supports |
| `inputs` | yes | Settings that the admin gives. Use `[]` for none |
| `secrets` | yes | Credentials that the admin gives. Use `[]` for none |
| `oauth` | no | Account connections. See [Connectors](#connectors) |
| `permissions` | no | Hosts that the agent may reach, and lines for the review card |
| `management` | no | The label and the file of the management page |
| `controls` | no | The path of the controls file |
| `probes` | no | The path of the probes file |
| `service` | no | The rights of an outside service. See [Outside service](#outside-service) |
| `channels` | no | Kept for older packs. It does not turn a channel on |
| `artifacts` | yes | The paths of sources, specs, queries and artifact folders |
| `health` | yes | Names of checks and readiness groups |

### Metadata

- `id` is a lowercase slug, such as `bike-rentals`. It never changes. The ids
  of the built-in packs are reserved.
- `version` is a semantic version, such as `0.1.0`. Raise it for each
  release.
- `publisher` and `category` are lowercase slugs.

### Compatibility

```yaml
compatibility:
  databases:
    - engine: mysql
      versions: ">=8.0"
```

- `databases` lists the database engines: `mariadb`, `mysql` or `postgres`.
  OpenNeko checks a bound database against this list. The `database_version`
  probe checks the version. Leave out `compatibility` for a pack with no
  database source.
- To check the version of the application, write a probe. See
  [Probes](#probes).
- Older packs also hold `compatibility.openneko`, `compatibility.graphjin` and
  `compatibility.applications`. OpenNeko never read them. An installed pack
  with them keeps working; the check of a new pack refuses them.

### Permissions

```yaml
permissions:
  network: [api.bikes.example]
  review:
    apiWrite: Day-rate changes and booking notes wait for approval.
```

- `network` lists hosts. The review card shows them. The agent's terminal may
  reach them when an admin allows it. List every host of the OAuth endpoints.
- `review` sets lines of the review card by key. A key such as `database`,
  `apiWrite`, `oauth` or `network` replaces the line that OpenNeko writes.
  The card gives each known key a title in business words, such as "Reads
  customer personal details" for `customerPii` and "Reads payment details"
  for `paymentData`. Write each value as a short sentence for an operations
  person, with no field names.

### Health

```yaml
health:
  readiness:
    rentals: [rentals-reachable]
```

Each readiness group lists check names. A name is a built-in check (`db-connect`,
`db-read-only`, `graphjin-reload`, `analytics-smoke`, `queries`) or an id from
the probes file. Each key of `readiness` is a readiness group. A watcher names
a group in `readinessSignals`. A pack with no DeepORG artifacts must keep all
these lists empty.

## Inputs and secrets

### Inputs

An input is a setting that the admin gives at install.

```yaml
inputs:
  - key: rentals.base_url
    label: Booking system address
    type: url
    required: true
    description: The address of the booking system API, such as https://api.bikes.example.
  - key: rentals.currency
    label: Rate currency
    type: string
    default: EUR
```

| Field | What it does |
| --- | --- |
| `key` | Lowercase, with letters, digits, `.`, `_` and `-`. Start the key with a short pack prefix |
| `type` | `string`, `url`, `integer`, `enum`, `timezone` or `boolean` |
| `required` | `true` stops the install when the admin gives no value. The default is `false` |
| `default` | The value when the admin gives none |
| `values` | The choices of an `enum` input. Required for `enum`, refused for other types |
| `discover` | `true` when a probe can find the value |
| `label` | The name of the field on the settings form, such as "Most money one change may move". Up to 80 characters. Without it, the form shows the key in plain words, and the pack check warns |
| `description` | The help line under the field on the settings form. Write it for an operations person |
| `valueLabels` | The words for each choice of an `enum` input, such as `{mariadb: MariaDB}`. Each key must be one of `values`. A choice with no label shows in plain words |
| `upgradeChoice` | A question for the admin after an upgrade. See below |

A `url` input must be an `http` or `https` address. A `timezone` input must
be an IANA name, such as `Europe/Amsterdam`.

### Secrets

A secret is a credential. The pack declares its key. The admin gives the value
on the settings page, or with `openneko secrets set pack.<pack id> <KEY>`. The
key in the secrets store is the secret key in capitals, with `_` for each
other sign: `rentals.api_token` becomes `RENTALS_API_TOKEN`.

```yaml
secrets:
  - key: rentals.api_token
    label: Booking system access key
    purpose: graphjin_api_auth
    required: true
```

`label` is the name of the field on the settings form, as for an input.

| `purpose` | Use it for |
| --- | --- |
| `graphjin_source` | A database user or password |
| `graphjin_api_auth` | An API token or key |
| `pack_runtime` | Another credential |
| `pack_oauth_client` | The client secret of an OAuth connection |
| `pack_oauth_token` | An OAuth access or refresh token. People never type it |

`required` is `true` when you leave it out. An optional secret with no value
turns off the authentication of its source; the source is then view only.

Never put a credential value in a pack file, a skill or an example.

### Templates

A source can take a value from an input or a secret:

- `"{{rentals.base_url}}"` is the value of the input `rentals.base_url`.
- `"{{secret.rentals.api_token}}"` is the value of the secret
  `rentals.api_token`.

A template must fill the whole value. `"{{rentals.base_url}}/v1"` fails. Put
the full address in the input. A credential field must hold a secret template.

### Upgrade choice

Use `upgradeChoice` when a new version gives the admin a choice that an older
version made for them. The input must be an `enum` whose values hold `ask` and
`auto`. A policy names the input in `modeInput`.

```yaml
inputs:
  - key: search.approval
    type: enum
    values: [ask, auto]
    default: ask
    upgradeChoice:
      question: Web search runs each search with no approval.
      line: Each search sends its search text out of this install. Choose whether a person approves each search.
```

OpenNeko asks the question once, on the admin rules page, when the policy is in
auto mode and the install has no value for the input. The answer sets the
policy mode and goes into the install settings. `question` has at most 200
characters, `line` at most 500.

## Sources

A source file lists the sources of the pack. Name it in
`artifacts.graphjin.sources`.

### API sources

```yaml
sources:
  - key: source.rentals
    name: rentals
    kind: api
    base_url: "{{rentals.base_url}}"
    openapi: graphjin/specs/rentals.yaml
    operations:
      listBikes: { expose_top_level: true }
      getBike: { expose_top_level: true }
      listBookings: { expose_top_level: true }
    auth:
      type: bearer
      token: "{{secret.rentals.api_token}}"
    read_only: false
    capabilities: { api.read: true, api.write: true, api.delete: false }
    executor:
      root_prefix: rentals_
      roles:
        - name: rentals_routine_executor
          comment: Runs routine changes within the caps
          classes: [2]
        - name: rentals_approved_executor
          comment: Runs changes after a person approves them
```

| Field | What it does |
| --- | --- |
| `name` | The source name. Actions, metrics and probes use it |
| `key` | The stable identity. The default is `source.<name>` |
| `kind` | `api` |
| `base_url` | The address of the API, `http` or `https`, with no user name or password |
| `openapi` | The bundled spec of the API. It must be in `artifacts.graphjin.specs` |
| `extra_specs` | More specs for the same source. Each entry has `openapi` and optional `hidden_operations` |
| `operations` | Read operations to show at the top level: `{operationId}: { expose_top_level: true }`. Each must be a GET |
| `auth` | `bearer` with `token`, or `api_key` with `key_name`, `key_value` and `key_in` (`header` or `query`) |
| `read_only` | `false` only when `capabilities` asks for `api.write` or `api.delete` |
| `capabilities` | `api.read`, `api.write`, `api.delete`, each `true` or `false` |
| `executor` | The DeepORG roles that run writes. Required for change sets |

Prefer a header for an API key. A query value can appear in the logs of the
provider and of a proxy.

`executor.root_prefix` is required. DeepORG puts it before each write name,
so each `mutationRoot` of the source must start with it. Each role needs a
`name` and a `comment`. A role with `classes` runs only operations whose
`defaultClass` is in the list. A role without `classes` runs every operation.

Declaring write access does not turn a write on. Each write still needs an
action and a policy, and write policies install turned off.

**Addresses.** OpenNeko checks the address of `base_url` at install, at
upgrade, and when a probe or a change set connects. A cloud metadata name or
address, a link-local address and a number host such as `2130706433` always
stop it. A loopback or private address, or a `localhost` name, stops it unless
a person typed the whole host. That is true only when all these hold:

- `base_url` is one input, such as `"{{shop.base_url}}"`, with an optional
  path after it.
- The input has no `default`, no `values` and no `discover`.
- No probe sets the input.
- The admin saved a value for it.

### Database sources

A database source reads a database through DeepORG. It is always read only.

```yaml
sources:
  - key: source.shop_reports
    name: shop_reports
    kind: database
    type: "{{database.type}}"
    host: "{{database.host}}"
    port: "{{database.port}}"
    dbname: "{{database.name}}"
    table_prefix: "{{shop.table_prefix}}"
    user: "{{secret.database.username}}"
    password: "{{secret.database.password}}"
    read_only: true
    allowlist:
      tables: [orders, order_items, customers]
      probe_tables: [settings]
    blocklist:
      tables: [admin_users]
      columns: [orders.secret_code, password_hash]
```

- `type` is `postgres`, `mysql` or `mariadb`.
- `allowlist.tables` lists the tables that people and the agent can read.
  OpenNeko reads the table list of the database at install. It shows only the
  listed tables that exist, and blocks every other table.
- `allowlist.probe_tables` lists tables that only a probe reads.
- `blocklist.tables` blocks a table, also when the allowlist names it.
- `blocklist.columns` blocks columns. `orders.secret_code` blocks one column of
  one table. A name without a table blocks the column in every table.
- A source with a blocklist must have an allowlist.
- `table_prefix` is the prefix of every table name. Take it from an input, so
  that a probe can find it. Saved queries use table names without the prefix.

A pack with table limits needs the DeepORG whose config folder OpenNeko
manages. The table list and the database probes work with MySQL and MariaDB.

A database source with no connection settings is a reference to a source that
the admin already has. Give only `name`, `kind` and `read_only: true`. At
install, bind it with `--bind <source key>=<existing source name>`, or select
an organization data source with `--source-id`. The bound source must be read
only.

## Specs, relationships and saved queries

### OpenAPI specs

List each spec in `artifacts.graphjin.specs`. A spec needs `openapi` and
`paths`. Describe the real paths, methods, parameters, bodies and replies of
the API. Every `$ref` must be local, such as `#/components/schemas/Bike`.

Each operation that a pack uses needs an `operationId`. DeepORG names a read
from the source name and the operation, such as `rentals_list_bikes` for
`listBikes` on the source `rentals`. A write takes the name that the action
gives in `mutationRoot`.

### Relationships

The relationships file joins tables of one source. Use an empty list when the
pack needs no joins.

```yaml
key: relationships.rentals
targetRef: rentals
source: rentals
relationships: []
```

Each relationship has `left`, `right` and `cardinality`: `one_to_one`,
`one_to_many`, `many_to_one` or `many_to_many`.

### Saved queries

Name the folder in `artifacts.graphjin.savedQueries`. Each file holds one
GraphQL read query. The file name without its extension is the query name.

```graphql
query OpenOrders {
  orders(where: { status: { eq: "open" } }) {
    count_id
  }
}
```

Keep file names stable. A file name is part of the identity of the query.

## Skills, workflows, metrics and watchers

### Stable identities

Each metric, workflow, watcher, action and policy file declares `key` and
`targetRef`:

- `key` is the identity in the pack, such as `metric.open_orders`. It has the
  form `<kind>.<name>`, in lowercase.
- `targetRef` is the name of the installed item, such as
  `shop-reports.metric.open_orders`. Start it with the pack id, so that it
  does not collide with another pack.

Keep both stable across versions. OpenNeko uses them to track ownership and
changes. A skill takes its identity from its folder name.

### Skills

A skill is a folder with a `SKILL.md`. The file starts with `name` and
`description` front matter. Tell the agent which sources to read, what to
produce and which actions it may propose.

```markdown
---
name: bike-rentals-desk
description: Read bikes and bookings from the booking system, and prepare day-rate changes and booking notes for approval.
---
```

### Workflows

```yaml
key: workflow.order_backlog
targetRef: shop-reports.workflow.order_backlog
name: Order backlog review
description: Explain why open orders are piling up.
enabled: false
status: active
goal: Use the shop-reports-review skill. Explain the open order backlog and name the oldest orders.
schedule: null
outputContract:
  kind: finding
  required: [title, body]
```

- `schedule` is `null` or `{cron, timezoneInput, enabled}`. `timezoneInput`
  names a `timezone` input.
- `networkHosts` lists hosts that the web tool may read in this workflow.
- `outputContract.required` lists at least one field of the result.

### Metrics

A metric runs a saved query on a schedule and keeps one number.

```yaml
key: metric.open_orders
targetRef: shop-reports.metric.open_orders
title: Open orders
description: Orders that are not shipped yet.
role: operations
chartHint: metric
unit: count
directionGood: down
cadence: hourly
calculationNote: Counts orders whose status is open.
execution:
  mode: saved_query
  source: shop_reports
  query: open_orders
  result: { kind: scalar, path: orders.0.count_id }
  freshnessSeconds: 3600
```

`execution.source` names a source. `execution.query` names a saved query.
`directionGood` is `up`, `down` or `neutral`.

### Watchers

A watcher runs a saved query and starts a workflow when a value crosses a
threshold.

```yaml
key: watcher.order_backlog
targetRef: shop-reports.watcher.order_backlog
name: Open order backlog
description: Starts the backlog review when more than 50 orders are open.
workflow: workflow.order_backlog
enabled: false
query: open_orders
valuePath: orders.0.count_id
operator: gt
threshold: 50
cadenceSeconds: 900
debounceSeconds: 1800
cooldownSeconds: 14400
severity: medium
dedupeKey: open-order-backlog
readinessSignals: [reporting]
```

- `workflow` names the `key` of a workflow of the pack.
- `operator` is `gt`, `gte`, `lt`, `lte`, `eq` or `ne`.
- `severity` is `low`, `medium`, `high` or `critical`.
- Each `readinessSignals` entry names a group in `health.readiness`.

Install a watcher with `enabled: false` when the admin must confirm its
threshold first.

## Actions and policies

An action is a write that the agent may propose. A policy decides who
approves it. Every action file has these fields:

| Field | What it does |
| --- | --- |
| `key`, `targetRef` | The identity. See [Stable identities](#stable-identities) |
| `kind` | The action name, such as `bike_rentals.add_booking_note` |
| `description` | What the action does. The agent reads it to choose the action |
| `readiness` | `capability` and `unavailableReasons` (one or more). A change set also gives `domain` |
| `inputSchema` | The JSON schema of the request |
| `adapter` | How OpenNeko runs the action |

There are four adapters:

| `adapter.kind` | Use it for |
| --- | --- |
| `graphjin_api_operation` | One API write, such as "send an email" or "add a note" |
| `changeset` | A governed change of many records, with a preview, a check after the write, and undo |
| `changeset_undo` | The undo of a change set |
| `handoff` | Evidence for work that a person finishes outside OpenNeko |

### Action kind and tool name

Start the kind with the pack id, such as `bike_rentals.change_day_rates`. A
kind may hold lowercase letters, digits, `_`, `.` and `-`. OpenNeko refuses
the kinds that it keeps for its own actions: `send_webhook`,
`graphjin.api_mutation`, `code_create_issue`, `code_draft_patch`,
`group_admin`, `user_admin`, `channel_admin`, `data_source_admin`,
`source_config_admin` and `eval_send_notice`.

The agent sees each action as a tool. The tool name may hold only lowercase
letters, digits and `_`, with at most 42 characters. OpenNeko puts `_` in
place of each other sign. When the name is too long or taken, it cuts the
name and adds a short hash. Keep the kind short and use `_` between words, so
that the tool name stays readable.

### API actions

A `graphjin_api_operation` action sends one declared write through DeepORG.

```yaml
key: action.add_booking_note
targetRef: bike-rentals.add_booking_note
kind: bike_rentals.add_booking_note
description: Add a short note to one booking, for example to record a late return.
label: Add a booking note
bodyChecks:
  - check: textLimit
    field: text
    max: 1000
    label: note
    owner: booking
readiness:
  capability: operator
  unavailableReasons: [token_missing]
inputSchema:
  type: object
  additionalProperties: false
  required: [operation, path, body]
  properties:
    operation: { type: string, enum: [add_note] }
    path: { type: object }
    body: { type: object }
example:
  operation: add_note
  path: { bookingId: BK-1042 }
  body: { text: The bike came back two hours late. }
adapter:
  kind: graphjin_api_operation
  source: rentals
  spec: rentals
  operations:
    add_note:
      operationId: addBookingNote
      mutationRoot: rentals_add_booking_note
      reversible: false
      idempotencyHeader: Idempotency-Key
  ambiguousOutcome: reconcile_required
  retry: never
```

The request names one operation and gives `path`, `query` and `body`
objects. OpenNeko sends that payload through a short-lived role.

| Field | What it does |
| --- | --- |
| `adapter.source`, `adapter.spec` | The API source and the file name of its spec, without the extension |
| `operations.<name>.operationId` | The operation in the spec. It must not be a GET |
| `operations.<name>.mutationRoot` | The GraphQL name of the write. With an executor, start it with `root_prefix` |
| `operations.<name>.idempotencyHeader` | A header that the spec declares. OpenNeko sends the request id in it, so a retry cannot act twice |
| `lockedBody` | Body fields that the agent cannot choose. Each takes the value of an input: `from: { input: resend.from }` |
| `targets` | Body fields that hold the targets, such as `[body.to, body.cc]`. With `as: email_domain`, a policy reads each address's domain |
| `label` | The short name on the approval card, such as `Add a booking note`. At most 80 characters |
| `example` | A sample request for the agent |
| `ambiguousOutcome`, `retry` | Always `reconcile_required` and `never` |

Write `label` and `description` in business words. An operations person
reads them on every approval card. Only an API action takes `label`. A change
set, undo or handoff action refuses it; its card uses the `recordLabel` of
each operation and the [activity words](#activity-words).

### Body checks

OpenNeko checks the `body` of each pack action when the agent proposes it and
again before it runs. First it runs the checks in `bodyChecks`, in order.
Then it runs the core checks. A declaration adds checks. It cannot turn off a
core check.

The core checks refuse a body when:

- a field such as `image_url`, `icon_url`, `thumbnail_url` or `logo_url`
  holds a URL that the receiver fetches;
- a link in the form `<https://host/path|text>` hides its host in its text;
- a `raw` field holds an email message whose HTML loads a URL or hides a
  link's host, or that holds an attachment;
- HTML in a text field loads a URL or hides a link's host.

| Check | What it does | Settings |
| --- | --- | --- |
| `fetchedFields` | Refuses a field, at any depth, that the receiver fetches from a URL, and an object whose `type` is in `blockTypes` | `fields`; optional `blockTypes`, `receiver` |
| `linkText` | Refuses a `<url\|text>` link whose text hides its host. Core also runs it | none |
| `linksOnly` | Refuses each URL in the fields, except the `url` of an object whose `type` is in `links`. That URL must be `http`, `https` or `mailto`. With `textShowsHost: true`, the object's text must show the host | `fields`; optional `links` (`type`, `textShowsHost`) |
| `switchOff` | Sets the fields to `false`, such as link previews. With `when`, only when that field is in the body | `fields`; optional `when` |
| `textLimit` | Refuses a text field longer than `max` characters | `field`, `max`; optional `label`, `owner` |
| `listLimit` | Refuses a field that is not a list of texts, a list longer than `maxItems`, or an item longer than `maxItemLength` | `field`, `maxItems`, `maxItemLength`; optional `item`, `items`, `owner` |
| `noAttachments` | Refuses a body that holds one of the fields | `fields`; optional `receiver`, `noun` |
| `safeHTML` | Reduces each field to safe HTML: text, headings, lists, tables and links. A link that hides its host gets the host after it | `fields`; optional `noun` |
| `mimeMessage` | Checks each field as a base64url email message, like the core `raw` check | `fields` |
| `channelReplyRule` | Applies the answer rule of a built-in channel to the place in the field | `channel` (`slack` or `telegram`), `field` |

A field setting is one body field name, such as `html`. Word settings
(`receiver`, `noun`, `label`, `owner`, `item`, `items`) take plain words of at
most 40 characters. They go into the refusal message. For example,
`label: note` with `owner: booking` gives "the note has 1001 characters; a
booking needs at most 1000".

### Policies

A policy decides what happens to an action. Name the policy folder in
`artifacts.policies`.

```yaml
key: policy.rate_changes
targetRef: bike-rentals.policy.rate_changes
name: Bike rental changes
description: A person approves each day-rate change, each undo and each booking note.
appliesToKinds: [bike_rentals.change_day_rates, bike_rentals.undo_change, bike_rentals.add_booking_note]
appliesToScopes: [external]
mode: ask
approverRole: admin
priority: 10
enabled: true
allowedTargets: {}
limits:
  retry: never
```

| Field | What it does |
| --- | --- |
| `appliesToKinds` | The action kinds of the policy |
| `appliesToScopes` | `external` for writes to another system, `internal` for work inside OpenNeko |
| `mode` | `ask` (a person approves), `auto` (no approval), `draft` (a person finishes the draft) or `never` |
| `modeInput` | An `enum` input. When the admin picks `ask` or `auto`, the policy takes that mode |
| `approverRole` | `admin` |
| `priority` | OpenNeko tries the policies with the lowest number first |
| `allowedTargets` | `{patterns: [...], on_miss: next}` limits targets, such as `*.example.com`. With `on_miss: next`, a target that does not match goes to the next policy |
| `limits` | Extra limits that the action runtime reads |

A policy that covers an API action, a change set or an undo installs turned
off. An admin turns it on. An upgrade keeps the admin's choice.

## Change sets

A `changeset` action changes many records of one API source as one approved
set. The flow is:

1. The agent proposes a change with rows.
2. OpenNeko reads each record and stores its old values.
3. OpenNeko classifies the change and checks it against the caps. The
   approval card shows the old and new values.
4. After approval, OpenNeko reads each record again. When a value changed
   since step 2, it stops that row.
5. OpenNeko writes each row through DeepORG.
6. OpenNeko reads each record again and checks the new values.
7. A person can undo the change. The undo is a new change with the old values.

A row whose write may have reached the system is marked for a person to check.
OpenNeko never retries it.

### The request

The agent sends this request. Describe it in the action's `description` and
`inputSchema`.

```json
{
  "operation": "rate_update",
  "scope": { "shop": "main" },
  "idempotency_key": "rates-2026-12-19-a",
  "rows": [
    { "entity_ref": "CITY-07", "path": { "bikeId": 7 }, "body": { "day_rate": 24 } }
  ]
}
```

- `operation` names an operation of the adapter.
- `scope` is a non-empty object that names the place of the change.
- `idempotency_key` has 8 to 200 characters.
- Each row has `entity_ref`, and optional `path`, `query` and `body`.
- Core computes the money that a change moves from the fields whose unit is
  `money`. A request does not send it.

### The action file

```yaml
key: action.change_day_rates
targetRef: bike-rentals.change_day_rates
kind: bike_rentals.change_day_rates
description: >-
  Change the day rate of one or more bikes. Give each bike's code in entity_ref,
  its id in path.bikeId and the new rate in body.day_rate.
domain: rates
readiness:
  capability: operator
  domain: rates
  unavailableReasons: [token_missing, token_invalid]
inputSchema:
  type: object
  additionalProperties: false
  required: [operation, scope, rows, idempotency_key]
  properties:
    operation: { type: string, enum: [rate_update] }
    scope: { type: object }
    rows: { type: array, minItems: 1, maxItems: 20 }
    idempotency_key: { type: string, minLength: 8, maxLength: 200 }
adapter:
  kind: changeset
  source: rentals
  spec: rentals
  ambiguousOutcome: reconcile_required
  retry: never
  roles:
    "1": rentals_approved_executor
    "2": rentals_routine_executor
  operations:
    rate_update:
      operationId: updateBike
      mutationRoot: rentals_update_bike
      readPath: /bikes/{bikeId}
      numericPathParams: [bikeId]
      defaultClass: 2
      entityType: bike
      recordLabel: day rate
      entityIdField: code
      reversible: true
      inverseOperation: rate_update
      units:
        day_rate: { unit: money, currencyInput: rentals.currency }
      bodyFields: [day_rate]
      confirm:
        rules:
          - equals: { read: day_rate, expected: day_rate }
```

The `adapter` holds the rules of the change. A change set writes only to an
API source of the pack. The source must use `bearer` authentication or
`api_key` with `key_in: header`: OpenNeko reads records with that token or
key. The load check refuses a source with no sign-in or with a key in the
query.

| Adapter field | What it does |
| --- | --- |
| `source`, `spec` | The API source and its spec |
| `roles` | The executor role for each risk class: `"1"` runs after a person approves, `"2"` runs automatic changes |
| `readPrefix` | Text before each read path, such as `/rest/{{shop.store_code}}` |
| `pathDefaults` | Path values that every row gets, from inputs |
| `receipt` | A read that OpenNeko runs after the change: `name`, `query`, `field`. The query is one read query with no variables, fragments or directives. Each root field must be a table in the `allowlist.tables` of a database source of the pack |
| `minimizePreview` | Show only field names and hashes in the preview. Use it for personal data |
| `systemLabel` | The business name of the system, such as `the store`. At most 40 characters. The reason that a change needs checking uses it: "The store still holds a special price of AED 0.00 for MB01. Check the product in the store." Without it, the reason uses the pack name |

OpenNeko reads records at the source's `base_url` only, through the egress
guard, and follows no redirect.

### Operations

Each operation needs these fields:

| Field | What it does |
| --- | --- |
| `operationId`, `mutationRoot` | The write in the spec and its GraphQL name |
| `defaultClass` | The risk class when every field is reviewed: `1` needs a person, `2` can run automatically |
| `entityType` | The type of record, such as `bike`. The controls file classifies fields by it |
| `reversible` | Whether an undo can restore the old values |
| `recordLabel` | The business name of one record, such as `day rate`. At most 40 characters |

Optional fields:

| Field | What it does |
| --- | --- |
| `readPath` | The GET path that reads one record. `{name}` takes a path value of the row |
| `numericPathParams` | Path values that must be numbers |
| `bodyKey` | The body field that holds the record, such as `product` |
| `entityIdField` | The field of the record that names it, such as `code`, or the reply field that gives the id of a new record |
| `effect` | `create` reads no record before the write. `delete` passes when the record is gone. The default is `update` |
| `inverseOperation` | The operation that undoes this one |
| `identity` | `{pathParam, bodyField, label}`: a body field that must equal a positive path value |
| `omitPath` | Send the write without path values |
| `lookup` | Find one record by key fields with query parameters: `label`, `keys`, `collection`, `query`. In `query`, `{n}` is the key number, `{key}` the key name and `{value}` its value |
| `async` | The write returns a job. OpenNeko polls `statusPath` until each item has a `terminal` status. `success` lists the good statuses. Also `idFields`, `listFields`, `statusFields`, optional `timeoutSeconds` |
| `resultMode` | `sync` or `async_bulk` |
| `reread` | A path to read after the write. `{result}` is the number that the write returned |
| `expect` | Set a field of the expected record from a path value (`fromPath`), or from a second read (`read`) with `otherwise` |
| `confirm` | How the read after the write proves the write. See below |
| `units` | The unit of each changed field. See below |

### Record labels

The approval card and the activity list name each record. OpenNeko takes the
name from what core reads, never from the agent's `entity_ref`:

1. the `lookup` keys of the one record that the body names;
2. the `entityIdField` of the record that OpenNeko read before the change;
3. the `identity` path value;
4. the path values of `readPath`;
5. for a new record, the `entityIdField` of the body;
6. for an operation without `readPath`, the one value of `entityIdField` in
   the body, such as the SKU of each price in a list.

When none of these gives a name, the card shows "1" and the `recordLabel`,
such as "1 day rate". Choose an `entityIdField` that people know, such as a
code or a SKU, and that the read reply holds. Write `recordLabel` as a
business noun.

An operation without `readPath` whose `recordLabel` differs from its
`entityType` adds or removes a part of the record. Its card names the part:
"Remove the special price of MB01.", with the headline "Remove a special
price".

A row of an operation that lists `bodyFields` needs a body. OpenNeko refuses
an empty body and names the fields that the body may hold.

Before it prepares an update, OpenNeko compares each row with the record that
it read, by the rules of the check after a write. A row that changes nothing
leaves the change set, and the card names only the items that differ. When no
row changes anything, OpenNeko prepares nothing and says so: "MB01 already has
a special price of €25.00. Nothing needs to change."

### Units and money

`units` tells the card how to show each changed field:

```yaml
units:
  day_rate: { unit: money, currencyInput: rentals.currency }
  discount: { unit: percent }
  seats: { unit: count }
  ends_on: { unit: date }
  amount:
    unit: money
    currencyField: currency
    unitBy: { field: amount_type, values: { percent: percent } }
```

- `unit` is `money`, `percent`, `count` or `date`.
- A `date` field holds a date, with or without a time. It takes no other
  setting. The card writes it in plain form, such as "20 January 2027". The
  check after a write compares it by calendar day when the asked value has no
  time, so `2027-01-20` matches the `2027-01-20 00:00:00` that a store reads
  back. When the asked value has a time, the check compares the instant. An
  item of a keyed list uses its code as the field name, such as
  `special_to_date: { unit: date }` for the `special_to_date` item.
- A money field takes its currency from an input (`currencyInput`), or from a
  field of the same record (`currencyField`). The currency is a three-letter
  code, such as `EUR`. OpenNeko refuses a change with any other currency text.
- `currencyInput` must name a declared input. A probe can discover the input.
- OpenNeko reads `currencyField` and `unitBy` from the record that core read.
  It reads them from the body only for a new record.
- `unitBy` picks another unit from the value of a field of the record.
- A field in a list, such as a list of prices, uses the same name.
- `in` limits a field to the items of named lists. With `key` and `codes`,
  only an item whose `key` field is one of the codes carries the amount:

  ```yaml
  value:
    unit: money
    currencyInput: shop.currency
    in:
      - list: custom_attributes
        key: attribute_code
        codes: [special_price, cost]
        labels: { special_price: special price, cost: cost, special_to_date: special price end date }
        none: { special_to_date: no end date }
        clear: "null"
        baselines: { special_price: price }
        with: { special_price: [special_from_date, special_to_date] }
      - { list: tier_prices }
  ```

  A keyed list pairs the items of the body and of the record by the key. An
  item that the body leaves out does not count.
- `labels` is optional and needs `key`. It gives each code the words that the
  approval card shows: "Change the special price of MB01 from €30.00 to
  €25.00." A code with no label shows its name in plain words. The card names
  only the items that the change sets.
- `none` is optional and needs `key`. It gives, by code, the words for an item
  that the record does not hold: "Change the special price end date of MB01
  from no end date to 20 January 2027." Without it, the card writes "no" and
  the label, such as "no special price".
- `clear` is optional and needs `key`. It says how the system removes the value
  of an item: `"null"` sends the item with a JSON null value, `empty` sends it
  with an empty text. Write `"null"` in quotes, because YAML reads a bare
  `null` as no value. Use `empty` for a text field and `"null"` for a number
  field, because a store can keep an empty text in a number field as zero,
  and a zero price is a real price. An undo then removes an item that the
  change added: "Remove the special price of MB01." The check after a write
  reads an absent, null or empty item as removed, and a stored zero as kept.
  Without `clear`, OpenNeko cannot undo an added item.
  The change card says so before approval, and an undo becomes a task for a
  person that names the item.
- `baselines` is optional and needs `key`. It names, by code, another money
  field of the same record, or another code of the list, that stands in when
  the record holds no value for the item. A new special price of 7,000 on a
  price of 7,700 then moves 700, not 7,000. The exposure, the daily limit and
  the `delta` rule count from the baseline. A change that removes the item
  counts the move back to the baseline: removing that special price moves
  700. The card still says "from no special price to €7,000.00", and an undo
  counts nothing. Declare a baseline only when the item replaces that field,
  as a special price replaces the price. Without a baseline, the whole value
  of a new or removed item counts.
- `with` is optional and needs `key`, `clear` and a listed code. It names, by
  code, the items that the system sets by itself together with the item, such
  as the start date that a store adds to a new special price. An undo clears
  each of these items that the record did not hold before, and puts back the
  ones it held. A change that removes the item also clears the ones that the
  record holds. The card names only the item: "Remove the special price of
  MB01." A change that sets or clears one of these items, while the record
  holds a value for the item, counts as the move from the baseline to that
  value: a new end date for a stored special price of 1 on a price of 7,700
  moves 7,699, and the `delta` rule sees the same move. A change to these
  items when the record holds no value for the item counts nothing.
- A value of a field that declares a number unit (money, percent, or count)
  matches when it holds the same exact decimal, so the check after a write
  accepts the `7000.000000` that a store reads back for `7000`. A `date` field
  compares as a date. Every other field compares as text, so `1.10` and `1.1` differ in a product code. An
  item that the store adds by itself never fails the check.
- An operation with a money unit must list `bodyFields`: the fields that its
  body may hold, under `bodyKey` when the operation has one. Beside `bodyKey`,
  the body holds no field. OpenNeko refuses a body with any other field, so no
  money can travel in a field that the exposure and the daily limit do not
  count. Declare every money field that these fields can hold.
- A field that holds other fields, or a list of them, passes only when
  `bodyFields` names its inner fields with a dot, such as
  `tier_prices.qty` (a list counts as each of its items). A list of plain
  values, such as `website_ids`, needs no inner fields.
- `noMoney` names fields that carry no money, such as image lists. OpenNeko
  does not check what is inside them, so name a field there only when no
  amount can travel in it. A field in `units` cannot be in `noMoney`; the pack
  check refuses it. The install review shows the money fields that the limits
  count and, next to them, the fields that the pack says carry no money. It
  writes the money fields in plain words: the `labels` of a keyed list, the
  name of other lists, and the last part of each field name. It writes a field
  with no money only when `fieldLabels` gives it words, such as
  `{media_gallery_entries: product images}`. Each key of `fieldLabels` must be
  in `noMoney`. The raw names of all fields are in its details part.
- A money field with `in` passes only inside one of its lists.

  ```yaml
  bodyFields: [sku, price, tier_prices.qty, tier_prices.value]
  noMoney: [media_gallery_entries]
  ```
- With no known currency, the card shows the plain number.

A field with `unit: percent` and a new value of 90 or more stops the change,
whatever the pack declares.

### Confirm rules

`confirm` has `ignore` (fields to skip), `map` (a value that the system shows
under another name) and `rules`. Every rule must pass. With no rules, the
record must contain every expected value. A list body confirms only for an
operation with a `lookup`.

| Rule | Passes when |
| --- | --- |
| `contains: true` | The record contains every expected value |
| `equals: {read, expected}` or `equals: {read, value}` | The record field equals the expected field or the value |
| `notEquals` | The same check fails |
| `anyOf` | One of two or more rules passes |
| `anyItem: {read, field}` | One item of the list `read` has the expected text in `field` |
| `eachItem: {read, expected, keys}` | Each expected item matches an item of the list `read` on all `keys` |

### Undo

A `changeset_undo` action undoes a change of its own pack:

```yaml
adapter:
  kind: changeset_undo
```

The request gives `changeset_id`, or `entity_ref` for the latest change of
one record, or neither for the latest change. With neither, and recent changes
of more than one record, OpenNeko lists them and asks which one to undo. The
undo uses the `inverseOperation` of each operation. It takes only changes
that the person may see. `idempotency_key` is optional.

Give every reversible operation an `inverseOperation`, and give the pack one
undo action.

## Handoffs

A `handoff` action stores evidence for a person. It never runs the change.
Use it for work that a person must finish in the system, such as a refund.

```yaml
adapter:
  kind: handoff
  handoffKinds: [booking_refund]
  recordLabels: { booking_refund: booking }
```

The request gives `handoff_kind`, `entity_ref`, `draft` and `evidence`.
`recordLabels` is optional. It names the kind of record of each handoff kind,
so the approval card says "A person does this task for booking 1042."
OpenNeko refuses a kind that the adapter does not list. The result tells the
person to finish the work in the place that `completeIn` of the controls file
names.

A `changeset`, `changeset_undo` or `handoff` adapter can list `legacyKinds`:
old adapter names that stored actions of an earlier version still carry. Only
built-in packs need them.

## Controls, caps and automatic rules

The controls file holds the rules of change sets. Name it in `controls`. A
change set needs it: without the file or its `capRules`, OpenNeko refuses to
prepare a change.

```yaml
domains:
  - {domain: rates, riskClass: 2, enabled: true}

completeIn: the booking system
handoffOnly:
  - '(?i)refund'

classifications:
  - {domain: rates, entityType: bike, attribute: day_rate, riskClass: 2, category: financial, rationale: A day rate changes often and the change can be undone}

caps:
  - {key: maxRowsPerChangeset, default: 20, input: rentals.max_bikes_per_change}
  - {key: maxRateDeltaPercent, default: 15, input: rentals.max_rate_change_percent}
  - {key: maxDailyAutoActions, default: 10}

capRules:
  - {kind: rows, cap: maxRowsPerChangeset}
  - kind: delta
    cap: maxRateDeltaPercent
    fields: [day_rate]
    message: The day rate moves {delta}%, more than the {cap}% limit, so a person must approve it.

autoRules: {dailyCap: maxDailyAutoActions}
```

### Risk classes

| Class | Meaning |
| --- | --- |
| `2` | The change can run automatically within the caps |
| `1` | A person must approve the change |
| `0` | OpenNeko does not run the change. A person finishes it outside OpenNeko |

A change takes the lowest class of its fields. A field that `classifications`
does not list for the domain and `entityType` gets class 1. An operation that
matches a `handoffOnly` pattern gets class 0.

### Controls fields

| Field | What it does |
| --- | --- |
| `domains` | The change areas. Each has `domain`, `riskClass` (`1` or `2`), `enabled` and optional `enabledInput` (a boolean input) |
| `handoffOnly` | Regular expressions on operation ids that a person must finish outside OpenNeko |
| `completeIn` | The place where a person finishes such work, such as `the booking system` |
| `classifications` | The reviewed fields: `domain`, `entityType` (or `*`), `attribute`, `riskClass`, `category` (`financial`, `pii`, `content`, `operational`), `rationale` |
| `structuralKeys` | Body keys that only hold other fields, such as `product` |
| `attributePairs` | A `{name, value}` field pair that sets one field, such as `{name: attribute_code, value: value}` |
| `caps` | Each cap: `key`, `default`, optional `input`. The admin can change the values later |
| `capRules` | The checks, in order. See below |
| `autoRules.dailyCap` | The cap of automatic changes in one day. Without it, no change runs automatically |
| `readinessHints` | A short next step for each readiness reason. `openneko pack status` shows it |
| `metricRuntime`, `watcherVariables` | Values for metrics and watchers. `{$probe: name, default}` takes a probe output, `{$input: key, default}` an input |
| `activity` | The words of the activity list. See [Activity words](#activity-words) |

### Cap rules

| `kind` | What it checks | Fields |
| --- | --- | --- |
| `rows` | The number of rows in one change | `cap` |
| `delta` | The percent change of each field. A larger change needs a person | `cap`, `fields`, `message`; optional `domains` |
| `ceiling` | The largest new value of the fields. With `block`, a value at or above `atLeast` stops the change | `cap`, `fields`, `message`; optional `domains`, `block` |
| `date_span` | The days from `from` to `to`, after the new values of `merge` go over the old record | `cap`, `from`, `to`, `message`; optional `domains`, `skipOperations`, `merge`, `required` |
| `exposure` | The money that the change moves: for each field of unit `money`, the difference from the record that core read, item by item. A delete counts the money it removes. A money value that is not a plain number, such as `1,000` or `1e3`, refuses the change | `cap` |
| `daily_exposure` | The money that the applied and waiting changes of the domain moved in the last 24 hours, plus this change | `cap` |

When a pack declares an `exposure` rule but no `daily_exposure` rule for a
domain, core sets the daily limit to three times the `exposure` cap.

Core checks the daily limit when it prepares a change and again when the
approved change starts, under a lock of the pack domain, so two changes at
once cannot both pass. The daily limit has no currency of its own, so the
sum adds the plain amounts of every currency of the day: 100 EUR and 100 USD
count as 200, with no exchange rate. When you need a strict limit, give the
domain one currency. A change with money in two currencies is refused. When the whole day is in the currency of the change,
the refusal shows each amount as money; else it shows plain numbers. An undo is not checked against the daily limit, because it puts back
a known earlier state. The change that it undoes still counts for the day,
so a change and its undo cannot free room for more changes.

A message can hold `{cap}`. A `delta` message can also hold `{delta}`. A
`ceiling` rule on a field that an operation of its domains declares as
`percent` (directly or through `unitBy`) needs a `block` with `atLeast` at 90
or less. A `ceiling` rule on a field whose name holds `percent`, `pct` or
`discount` needs a declared unit for that field in an operation of its
domains. A cap whose key ends in `Percent` needs a `block` at 90 or less.

### Automatic rules

An admin can let routine changes run with no approval. This needs all of:

- a domain with risk class 2, which the admin switches to automatic;
- a change whose fields are all reviewed with class 2;
- `autoRules.dailyCap` in the controls file.

An automatic rule stops when it reaches its daily cap. An admin must turn it
on again.

### The controls route

An admin reads and changes the controls at
`/api/v1/admin/packs/{packId}/controls`, or on the management page. A change
sends one `action`:

| Action | What it changes |
| --- | --- |
| `update_domain` | Turns a domain on or off, turns automatic changes on or off, or sets caps. Only a domain with risk class 2 can run changes automatically |
| `create_rule` | Saves an automatic rule for an automatic domain. Its daily cap cannot pass the `autoRules.dailyCap` value |
| `set_rule_status` | Turns one rule on or off |

OpenNeko refuses a domain or cap that the controls file does not declare.

## Probes, gates and canaries

The probes file tells OpenNeko how to check the pack's sources. Name it in
`probes`. OpenNeko runs it before each install, configure and upgrade, and
again in the doctor. A failed probe stops the install and shows its message.
Write each message for an operations person: say what is wrong and what to do.

Each id in the file must be unique and a lowercase slug.

### Probes

Each probe names a `source` and does one of three things:

| Field | What it does |
| --- | --- |
| `builtin: read_only_grants` | Reads the database account's grants. Fails when the account can change data |
| `builtin: database_version` | Checks the database version against `compatibility.databases`. `input` receives the database type |
| `builtin: table_prefix` | Finds the one prefix for which every table in `tables` exists. `detect` names the table that shows a prefix. `input` holds and receives the prefix |
| `sql` | Runs one plain `SELECT` from one table, written `{table:name}` |
| `http` | Sends a GET to `path` on an API source. `auth: true` sends the source's credentials |

A `sql` probe follows these rules:

- The table must be in `allowlist.tables` or `allowlist.probe_tables`, and not
  in `blocklist.tables`.
- The statement names no blocked column. It uses no `*`, join, subquery,
  comment or variable.
- It may call only `COALESCE`, `IFNULL`, `NULLIF`, `LOWER`, `UPPER`, `TRIM`,
  `COUNT`, `MIN`, `MAX` and `SUM`.
- Each `?` takes the input at the same place in `params`.
- It reads at most 1,000 rows and 1 MiB.

A probe can also declare:

- `expect: rows`: fail when the statement finds no rows.
- `expect: recent` with `withinSeconds`: fail when the first time value is
  older. With `soft`, the probe does not stop the install; the doctor shows
  a warning with the `ready` or `blocked` text.
- `match`: fail when the HTTP reply does not match the pattern. `output`
  keeps the match, at most 200 characters. `rename` changes a match to
  another text.
- `outputs`: keep rows (`rows`) or one column under a name.
- `discover`: set inputs from a key column and a value column. An input with a
  value keeps it.
- `remember: true`: save the output in the install record.
- `messages`: the text for each failure (`status`, `match`, `empty`, `stale`,
  `invalid`, `missing`, `several`). `{{name}}` inserts an input or an output.

An HTTP probe reaches only the address of its API source, or the `www.` form
of that address after a redirect.

### Gates

A gate checks access to the parts of an API source, with one GET for each
part. The HTTP status gives each part a reason.

```yaml
gates:
  - name: operator
    source: rentals
    parts:
      - name: rates
        path: /bikes?limit=1
    missingAuth: token_missing
    readyStatus: [2xx]
    reasons: {"401": token_invalid, "403": token_invalid}
    otherwise: token_invalid
    unreachable: token_invalid
    overall: [token_invalid]
    check: changes
    messages:
      ready: Day-rate changes are available.
      token_missing: View only. Add the booking system API token to allow day-rate changes.
      token_invalid: View only, because the booking system refused the API token.
      unknown: OpenNeko could not check the booking system.
```

- `readyStatus` statuses mean `ready`. `reasons` maps other statuses.
  `otherwise` covers the rest, and `unreachable` covers no reply.
- `missingAuth` is the reason when the source has no credentials.
- A part with `enabledInput` is off when that input is false; it takes the
  `disabled` reason.
- `overall` lists the reasons that decide the source's reason, first match
  first.
- `check` is the id of the gate on the management page.
- `messages` gives the doctor text for each reason, and `unknown` for no
  result.

**A change set or handoff with a `source` needs a gate.** Set
`readiness.capability` of the action to the gate `name`, and
`readiness.domain` to a part `name`. The gate must be on the same source.
Without a gate, the action installs blocked. An artifact whose reason is not
`ready` installs blocked.

### Canaries

A canary is a read through DeepORG after the install.

```yaml
canaries:
  - id: orders-canary
    query: "query OrdersCanary { orders(limit: 1) { id } }"
    path: orders
    expect: rows
    fail: OpenNeko cannot read the orders table.
  - id: secret-code-canary
    query: "query SecretCodeCanary { orders(limit: 1) { secret_code } }"
    path: orders
    expect: refused
    fail: The secret_code column is not blocked.
```

`expect: rows` needs a list at `path`. `expect: refused` needs DeepORG to
refuse the read; use it to prove that a blocked column stays blocked. A pack
with canaries runs them in place of the saved-query check. `doctor` and
`canaryCheck` give the doctor lines for a pass.

## The management page

A pack can declare a management page for admins:

```yaml
management:
  label: Manage bike rentals
  page: page.yaml
```

The link appears after install and configuration. It opens
`/admin/settings/packs/{packId}/manage`. The page file holds text only.
OpenNeko draws the page with its own controls. A text cannot hold markup,
`<`, `>`, a web address, `javascript:` or `{{ }}`.

```yaml
title: Bike rentals
description: Choose what OpenNeko may change in the booking system, and see what it changed.

shortcuts:
  title: Use your bike rentals pack
  items:
    - {place: chat, title: Ask about rentals, text: Open a chat and ask which bikes are due back today.}
    - {place: actions, title: Review proposed changes, text: Approve or reject a day-rate change that OpenNeko prepared.}

cards:
  - title: Change access
    description: Each change waits for approval unless an area allows routine changes to run automatically.
    sections:
      - kind: domainControls
        eligible: Routine day-rate changes in this area can run automatically.
        approvalOnly: An administrator approves every change in this area.
        automatic: Routine changes run automatically
        approval: Every change waits for approval
        autoLabel: Allow routine changes to run automatically
        summary: Up to {maxRowsPerChangeset} bikes per change.
        caps:
          - {key: maxRowsPerChangeset, label: Bikes per change}
          - {key: maxRateDeltaPercent, label: Rate change before approval (%), domains: [rates]}
      - kind: activity
        title: Recent activity
        empty: No changes yet.
        limit: 8
  - title: Health
    sections:
      - kind: checks
        items:
          changes: {label: Booking system changes, readyStatus: Changes available, notReadyStatus: View only}
```

The page starts with the pack's version and health, and ends with a card to
remove the pack. `shortcuts.items[].place` is `chat`, `workflows`, `actions`,
`skills` or `runs`. Each card has a `title`, an optional `description`, and
one or more `sections`:

| Section kind | What it shows | Fields |
| --- | --- | --- |
| `checks` | The health checks of the pack | `items`: per check id, `label`, `ready`, `notReady`, `readyStatus`, `notReadyStatus`. `areaChecks`: the same for each check id that starts with `prefix`; `{area}` in its `label` is the area label |
| `domainControls` | For each domain: a switch, a switch for automatic changes, and the caps | `eligible`, `approvalOnly`, `automatic`, `approval`, `autoLabel`; optional `enabledLabel`, `limitsLabel`, `summary`, `caps` |
| `notice` | A box of text that a person must read | `title`, `text` |
| `autoRules` | The automatic rules and a form to add one | `title`, `unavailable`; optional `description`, `areaLabel`, `noArea`, `defaults` (`dailyCap`, `cooldownSeconds`) |
| `activity` | The recent changes and handoffs | `title`, `empty`; optional `description`, `limit`, `execution`, `jobReference` |
| `handoffs` | The recent handoffs only | `title`, `empty`; optional `description` |

`domainControls` and `autoRules` need the controls file. Each cap names a
declared cap `key`; its `domains` name declared domains. `summary` can hold
`{capKey}` of a declared cap. `execution` gives the text for
`approval_required`, `controlled_automation_eligible` and `handoff_only`. The
domain labels come from `activity.areas` of the controls file.

The buttons of the page change only the pack's controls, or run the pack's
health check, upgrade and removal.

## Activity words

The `activity` section of the controls file gives the words of the activity
list: recent changes and handoffs.

```yaml
activity:
  app: Booking system
  areas: {rates: Day rates, "*": Rentals}
  changes:
    - domains: [rates]
      request: Day rate update
      completed: Day rate updated
      completedMany: Day rates updated
      reverted: Day rate restored
      revertedMany: Day rates restored
      completedText: Updated the day rates of {items}.
      revertedText: Restored the old day rates of {items}.
      noun: bike
      state: No current day rate change
  handoffArea: Refunds
  handoffs:
    booking_refund: {title: Refund a booking, description: Finish this refund in the booking system.}
  readiness:
    ready: Ready
    token_missing: The booking system API token is missing.
    unknown: OpenNeko could not check the booking system.
```

| Field | What it does |
| --- | --- |
| `app` | The name of the system |
| `areas` | The label of each domain. `*` labels a domain with no entry |
| `changes` | The text for each kind of change. OpenNeko uses the first entry that matches |
| `fallback` | The text for a change that no entry matches |
| `handoffArea` | The area label of a handoff |
| `handoffs`, `handoff` | The `title` and `description` of each handoff kind, and of any other kind |
| `readiness` | The text for each readiness reason. `unknown` covers a reason with no entry |

A `changes` entry matches on `domains`, `operationPrefix`,
`operationContains` and `rowField`, or on any entry of `anyOf`. Its texts are
`request`, `completed`, `completedMany`, `reverted`, `revertedMany`,
`completedText`, `revertedText` and `state`. A text can hold `{items}` (the
count with `noun` or `nouns`), `{area}` and `{areaLower}`.

## Connectors

A connector lets OpenNeko act with a person's or the company's account in
another system, through OAuth. Declare it in `oauth`. OpenNeko owns the
sign-in screens, the callback, token storage and token refresh. A pack has no
code for them.

| `oauth[].scope` | Who connects |
| --- | --- |
| `user` | An admin saves the OAuth client once. Each person connects their own account on **Integrations** |
| `deployment` | An admin connects one shared account on the pack settings page. This is the default |

```yaml
inputs:
  - key: team-tasks.oauth_client_id
    type: string
    required: false
    description: The OAuth client ID from your task service.
secrets:
  - key: team-tasks.oauth_client_secret
    purpose: pack_oauth_client
    required: false
  - key: team-tasks.access_token
    purpose: pack_oauth_token
    required: false
  - key: team-tasks.refresh_token
    purpose: pack_oauth_token
    required: false
oauth:
  - key: account
    providerLabel: Task service
    scope: user
    experience:
      description: Connect your task account so OpenNeko can read and update your tasks.
      setupInstructions: Create a web OAuth client and register the redirect address shown below. Save the client ID and secret. Each person then connects on Integrations.
      helpUrl: https://developer.tasks.example/oauth
    authorizationUrl: https://accounts.tasks.example/authorize
    tokenUrl: https://accounts.tasks.example/token
    userInfoUrl: https://api.tasks.example/me
    clientIdInput: team-tasks.oauth_client_id
    clientSecret: team-tasks.oauth_client_secret
    accessToken: team-tasks.access_token
    refreshToken: team-tasks.refresh_token
    scopes: [openid, email, tasks.read, tasks.write]
    authorizationParams: { access_type: offline }
permissions:
  network: [accounts.tasks.example, api.tasks.example]
```

Follow these rules:

- `clientIdInput` names a declared input. `clientSecret`, `accessToken` and
  `refreshToken` name declared secrets.
- Keep the client and token fields optional, so that the pack installs before
  the client exists.
- Every endpoint uses HTTPS, and its host is in `permissions.network`.
- `accountIdField` and `accountLabelField` name fields of the user-info reply.
  The defaults are `sub` and `email`.
- `experience` is optional. Its `description` (up to 500 characters) appears
  on Integrations. `setupInstructions` (up to 4,000 characters) appears with
  the callback address. `helpUrl` must use HTTPS.
- Put no deployment address or callback handler in the pack.

In each API source that uses a personal account, keep the normal bearer
template:

```yaml
auth:
  type: bearer
  token: "{{secret.team-tasks.access_token}}"
```

OpenNeko sees the matching `scope: user` connection. It sends the token of the
person who acts with each request and refreshes it when needed. Personal
connections need DeepORG 3.20.77 or later, with JWT turned on.

OpenNeko stores personal tokens encrypted in its own database, in the table
`pack_user_connection`, by organization, person, install and connection.
Disconnecting removes the person's tokens and cancels approvals that depend on
the account. Removing the pack deletes its personal connections. A change of
the shared client cancels the personal connections. A move from `deployment`
to `user` scope needs each person to connect again.

## Channels

Slack, Telegram and the HUD are built into OpenNeko. A pack does not turn a
channel on. An admin enters the channel settings under
**Admin → Settings → Channels**. OpenNeko keeps them in the secrets store under
`channel.<id>`:

- Slack needs `SLACK_BOT_TOKEN`, and `SLACK_APP_TOKEN` for its Socket Mode
  connection.
- Telegram needs `TELEGRAM_BOT_TOKEN`. `openneko web` polls Telegram every
  3 seconds. It uses the webhook in place of the poll when the admin stored
  `TELEGRAM_WEBHOOK_SECRET`, `OPENNEKO_PUBLIC_URL` is `https` on a public host,
  and Telegram reports `<OPENNEKO_PUBLIC_URL>/api/v1/channels/telegram/inbound`
  for the bot.
- The HUD needs no token. **Turn on** makes its signing secret. The HUD bridge
  posts to `<OPENNEKO_PUBLIC_URL>/api/v1/channels/hud/inbound`.

**Turn off** removes the channel's settings. Channel tokens are not pack
secrets. A manifest can still list `channels: [slack]`; OpenNeko accepts the
field for older packs and ignores it.

## Outside service

A capability that needs its own running code is an outside service in its own
repository. Declare the rights that the service needs. The list is closed.

```yaml
service:
  label: Call desk
  access: [runWorkflows, postMessages, actForPeople, sendEvents]
  events: [call.ended]
```

| Right | What the service can do |
| --- | --- |
| `runWorkflows` | List and run the workflows of its own pack, as the pack |
| `postMessages` | Post a message into the chat of a listed person, or of a bot of that person. The chat shows it as from the service. The agent reads it as data, not as instructions. It starts no run |
| `actForPeople` | Start and continue a task for one listed person, with exactly that person's rights |
| `sendEvents` | Send the events in `events`. An event reaches only the event subscriptions of the pack's own workflows |

`label` is the name that people see, at most 80 characters. The default is the
pack name. `events` is required with `sendEvents` and refused without it. An
event name is lowercase, such as `call.ended`.

### Access keys

An admin creates a key on the pack settings page, under **Access for the
<label> service**, or with `openneko pack access create <pack>`. OpenNeko
shows the key once and keeps only its digest.

- A key belongs to one organization and one pack. It holds the rights that
  the admin chose from the declared list. It can have an end date.
- `openneko pack access rotate` replaces the key and stops the old one at
  once. `revoke` stops it.
- When the pack stops declaring a right, the key loses it at once.
- The admin lists the people that the service may act for, with
  `openneko pack access people`. A call names the person by email. OpenNeko
  refuses a person who is not on the list, a person who cannot sign in, and
  every admin.
- A key opens only the door and its pack's event address. It cannot reach an
  admin route.
- Each use goes into the audit trail with the pack id, the person and the
  result.
- A key may send 60 requests a minute. `OPENNEKO_PACK_KEY_RATE_PER_MINUTE`
  changes the limit.

### Signed events

A key with `sendEvents` also gets a signing secret. Send each event to
`<OPENNEKO_PUBLIC_URL>/api/v1/hooks/packs/<pack id>` with these headers:

| Header | Value |
| --- | --- |
| `Authorization` | `Bearer <key>` |
| `X-OpenNeko-Event-Id` | A unique id of up to 128 letters, digits, `.`, `:`, `-` or `_` |
| `X-OpenNeko-Timestamp` | Seconds since 1970, at most five minutes from the server time |
| `X-OpenNeko-Signature` | `sha256=` and the hex HMAC-SHA256 of `<timestamp>.<event id>.<body>` with the signing secret |

The body is `{"event": "call.ended", "data": {...}}`. A second copy of an
event id gets `"duplicate": true` and starts no run. A subscription filter can
match the event name; the event source is the pack id.

## Install, upgrade and removal

### Install a pack

Built-in packs ship with OpenNeko. An admin selects **Install** under
**Admin → Settings → Packs**. This records the pack. The admin then gives the
settings, reviews them, and applies them.

A custom pack goes through upload, review and install:

```sh
zip -r bike-rentals.zip bike-rentals
openneko pack upload bike-rentals.zip
openneko secrets set pack.bike-rentals RENTALS_API_TOKEN
openneko pack install bike-rentals --input rentals.base_url=https://api.bikes.example
```

`openneko pack install` shows the review and asks for approval. Use `--yes`
to approve without the question. Use `--secret-ref <secret key>=<stored key>`
to take a secret from another key of the pack's section. The install:

1. checks the review hash;
2. runs the probes and saves the inputs that they find;
3. writes the secrets, sources, specs and saved queries to DeepORG;
4. writes the skills, workflows, metrics, watchers, policies and actions;
5. runs the canaries or the saved-query check;
6. records a receipt for each artifact.

A failure puts the skills, the DeepORG config, the files and the secrets back.

OpenNeko can install a pack into a DeepORG that runs outside OpenNeko. It then
sends the files through the `gj_config` API of that DeepORG. That DeepORG
needs `production: false`, the `config.read` and `config.write` capabilities,
`secrets.keystore.key` for a pack with credentials, and version 3.21.0 or
later. When that DeepORG has no auth, OpenNeko keeps the pack's API sources
read only.

### Versions and upgrade

- Raise `metadata.version` for each change. An uploaded version cannot
  change: upload a new version.
- Keep `key`, `targetRef`, file names and skill folder names stable. A new
  name is a new artifact.
- An upgrade keeps the changes that people made to installed artifacts. It
  stops when a change conflicts with the new version.
- An upgrade retires the artifacts that the new version drops.
- An upgrade keeps the on or off state of each policy.
- To drop all DeepORG artifacts from a pack, uninstall it first.

Run `openneko pack plan <pack>` to see the changes before an upgrade.

When the data connection of a pack does not answer, for example after the
database login changed, the review says so in plain words and reports no
drift for the DeepORG artifacts. Save the new login with configure: it keeps
the installed version. The label in the message comes from the input that
gives the database engine of the source, for example "Store database".

### Removal

`openneko pack uninstall <pack>`, or the last card of the management page,
removes a pack. It revokes and keeps the pack's DeepORG sources, removes its
saved queries, files and skill folders, deletes its secrets, and turns off its
metrics, watchers, workflows, policies and actions. History stays. A changed
artifact stops the removal and is marked as changed.

An admin can remove a pack whose data connection does not answer. OpenNeko
then turns off the pack in OpenNeko only, and warns that the read-only source
and the saved queries stay in DeepORG until a person removes them there.

## Safety rules that core always applies

Core applies these rules to every pack. A pack cannot turn them off.

- **No code.** An archive holds YAML, JSON, GraphQL and Markdown only. Core
  refuses links, executables, binary files and nested archives.
- **Closed schemas.** Core refuses an unknown field in the manifest, an
  artifact, the controls, the probes or the page.
- **Reserved action kinds.** A pack cannot use a kind of a core action.
- **Writes wait.** A policy that covers a write installs turned off. Each
  write runs through a short-lived DeepORG role.
- **Reads stay reads.** A GET cannot be a write. Saved queries, receipts and
  canaries are read queries. Database sources are read only. Probes run plain
  `SELECT` statements on allowed tables.
- **Change sets write only to API sources.** Core reads each record before
  and after the write and never retries an unclear write.
- **Unreviewed fields need a person.** A field that the controls file does not
  classify gets risk class 1.
- **Percent floor.** A new percent value of 90 or more stops the change.
- **Automatic changes have limits.** They need a class-2 domain and a daily
  cap, and a rule stops at its cap.
- **Record names come from the system.** The card never shows the record text
  that the agent wrote.
- **Body checks.** Core checks every action body for fetched URLs, hidden
  link hosts, unsafe HTML and email attachments. A pack can only add checks.
- **Credentials.** A credential field must be a secret template. Templates
  fill whole values.
- **Addresses.** Core refuses metadata, link-local and number hosts, and a
  private address that a person did not type.
- **Page text.** A page holds plain text only.
- **OAuth.** Endpoints use HTTPS on declared hosts. Core stores and refreshes
  tokens.
- **Outside service.** Its rights come from a closed list. Its key never
  opens an admin route and never acts for an admin.

## Worked example: bike rentals

This example builds a pack for an invented shop that rents bikes. Its booking
system has a small REST API. The pack lets the agent:

- read bikes and bookings;
- add a note to a booking, with approval;
- change day rates as a change set, with approval, caps and undo;
- hand a refund to a person.

The same files are in
[skills/pack-authoring/references/bike-rentals](skills/pack-authoring/references/bike-rentals).

### Step 1: the manifest

Make the folder and write `bike-rentals/pack.yaml`:

```yaml
apiVersion: openneko.app/v1
kind: SolutionPack
metadata:
  id: bike-rentals
  name: Bike rentals
  version: 0.1.0
  publisher: example
  category: operations

management:
  label: Manage bike rentals
  page: page.yaml

inputs:
  - key: rentals.base_url
    type: url
    required: true
    description: The address of the booking system API, such as https://api.bikes.example.
  - key: rentals.currency
    type: string
    default: EUR
    description: The currency of the day rates, as a three-letter code.
  - key: rentals.max_bikes_per_change
    type: integer
    default: 20
    description: The most bikes that one change can touch.
  - key: rentals.max_rate_change_percent
    type: integer
    default: 15
    description: A larger change of a day rate waits for a person.
  - key: rentals.timezone
    type: timezone
    default: Europe/Amsterdam

secrets:
  - key: rentals.api_token
    purpose: graphjin_api_auth
    required: true

permissions:
  review:
    apiWrite: Day-rate changes and booking notes wait for approval.

controls: controls.yaml
probes: probes.yaml

artifacts:
  graphjin:
    sources: graphjin/sources.yaml
    relationships: graphjin/relationships.yaml
    specs:
      - graphjin/specs/rentals.yaml
  workflows: workflows
  actions: actions
  policies: policies
  skills:
    - skills/bike-rentals-desk

health:
  readiness:
    rentals: [rentals-reachable]
```

### Step 2: the source, the spec and the relationships

`graphjin/sources.yaml` is the source in [API sources](#api-sources).

`graphjin/relationships.yaml`:

```yaml
key: relationships.rentals
targetRef: rentals
source: rentals
relationships: []
```

`graphjin/specs/rentals.yaml` describes five operations:

```yaml
openapi: 3.0.3
info:
  title: Bike rental booking API
  version: 1.0.0
servers:
  - url: https://api.bikes.example
security:
  - bearer: []
paths:
  /bikes:
    get:
      operationId: listBikes
      parameters:
        - { name: limit, in: query, schema: { type: integer, minimum: 1, maximum: 100 } }
      responses:
        "200": { $ref: "#/components/responses/BikeList" }
  /bikes/{bikeId}:
    get:
      operationId: getBike
      parameters:
        - { name: bikeId, in: path, required: true, schema: { type: integer } }
      responses:
        "200": { $ref: "#/components/responses/Bike" }
    patch:
      operationId: updateBike
      parameters:
        - { name: bikeId, in: path, required: true, schema: { type: integer } }
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              properties:
                day_rate: { type: number, minimum: 0 }
      responses:
        "200": { $ref: "#/components/responses/Bike" }
  /bookings:
    get:
      operationId: listBookings
      parameters:
        - { name: status, in: query, schema: { type: string, enum: [open, closed] } }
      responses:
        "200":
          description: Bookings
          content:
            application/json:
              schema: { type: array, items: { type: object } }
  /bookings/{bookingId}/notes:
    post:
      operationId: addBookingNote
      parameters:
        - { name: bookingId, in: path, required: true, schema: { type: string } }
        - { name: Idempotency-Key, in: header, required: false, schema: { type: string } }
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required: [text]
              properties:
                text: { type: string, maxLength: 1000 }
      responses:
        "201":
          description: Note added
components:
  securitySchemes:
    bearer: { type: http, scheme: bearer }
  schemas:
    Bike:
      type: object
      properties:
        id: { type: integer }
        code: { type: string }
        model: { type: string }
        day_rate: { type: number }
  responses:
    Bike:
      description: One bike
      content:
        application/json:
          schema: { $ref: "#/components/schemas/Bike" }
    BikeList:
      description: Bikes
      content:
        application/json:
          schema: { type: array, items: { $ref: "#/components/schemas/Bike" } }
```

Run the check now. Fix each error before you go on.

### Step 3: a skill and a workflow

`skills/bike-rentals-desk/SKILL.md`:

```markdown
---
name: bike-rentals-desk
description: Read bikes and bookings from the booking system, and prepare day-rate changes and booking notes for approval.
---

# Bike rentals desk

Read the bikes and the open bookings through the booking system source.
Name each bike by its code and each booking by its number.

To change day rates, use the change day rates action. Give the bike code in
`entity_ref`, the bike id in `path.bikeId` and the new rate in `body.day_rate`.
A person approves the change. To restore old rates, use the undo action.

Refunds always go to a person. Use the refund handoff and attach the booking
and the reason as evidence.
```

`workflows/morning_check.yaml`:

```yaml
key: workflow.morning_check
targetRef: bike-rentals.workflow.morning_check
name: Morning rental check
description: List the open bookings and the bikes that are due back today.
enabled: true
status: active
goal: >-
  Use the bike-rentals-desk skill. List today's open bookings and the bikes
  that are due back. Name each late return and suggest one next step.
schedule:
  cron: "0 8 * * *"
  timezoneInput: rentals.timezone
  enabled: false
outputContract:
  kind: finding
  required: [title, body]
```

### Step 4: actions and policies

`actions/add_booking_note.yaml` is the action in [API actions](#api-actions).

`actions/change_day_rates.yaml` is the action in [Change sets](#the-action-file).

`actions/undo_change.yaml`:

```yaml
key: action.undo_change
targetRef: bike-rentals.undo_change
kind: bike_rentals.undo_change
description: >-
  Undo an earlier change and restore the old values. Give the bike code in
  entity_ref or the change in changeset_id. With neither, OpenNeko takes the latest change.
domain: rates
readiness:
  capability: operator
  domain: rates
  unavailableReasons: [token_missing, token_invalid]
inputSchema:
  type: object
  additionalProperties: false
  properties:
    entity_ref: { type: string, minLength: 1, maxLength: 255 }
    changeset_id: { type: string, format: uuid }
    idempotency_key: { type: string, minLength: 8, maxLength: 200 }
adapter:
  kind: changeset_undo
```

`actions/refund_handoff.yaml`:

```yaml
key: action.refund_handoff
targetRef: bike-rentals.refund_handoff
kind: bike_rentals.refund_handoff
description: Prepare the evidence for a booking refund. A person finishes the refund in the booking system.
domain: rates
readiness:
  capability: operator
  domain: rates
  unavailableReasons: [token_missing]
inputSchema:
  type: object
  additionalProperties: false
  required: [handoff_kind, entity_ref, draft, evidence]
  properties:
    handoff_kind: { type: string, enum: [booking_refund] }
    entity_ref: { type: string, minLength: 1, maxLength: 255 }
    draft: { type: object }
    evidence: { type: object }
adapter:
  kind: handoff
  handoffKinds: [booking_refund]
```

`policies/rate_changes.yaml` is the policy in [Policies](#policies).
`policies/refund_handoffs.yaml`:

```yaml
key: policy.refund_handoffs
targetRef: bike-rentals.policy.refund_handoffs
name: Bike rental refund handoffs
description: OpenNeko prepares refund evidence. It never pays out money.
appliesToKinds: [bike_rentals.refund_handoff]
appliesToScopes: [internal]
mode: auto
priority: 20
enabled: true
allowedTargets: {}
limits:
  executePath: false
```

### Step 5: controls, probes and the page

`controls.yaml` is the file in
[Controls, caps and automatic rules](#controls-caps-and-automatic-rules), with
these additions:

```yaml
readinessHints:
  token_missing: add the booking system API token to turn on changes
  token_invalid: the booking system API token needs attention
```

and the `activity` section in [Activity words](#activity-words), with one more
reason under `readiness`:

```yaml
    token_invalid: The booking system refused the API token.
```

`probes.yaml` holds one HTTP probe and the gate in [Gates](#gates):

```yaml
probes:
  - id: rentals-reachable
    source: rentals
    http:
      path: /bikes?limit=1
      auth: true
    messages:
      status: "The booking system answered with HTTP {{status}}. Check the address and the API token."
```

`page.yaml` is the page in [The management page](#the-management-page), with
one more section in the first card, after `domainControls`:

```yaml
      - kind: notice
        title: What OpenNeko will not do
        text: OpenNeko never pays out a refund. It prepares the evidence, and a person finishes the refund in the booking system.
```

### Step 6: check, upload and install

```sh
skills/pack-authoring/scripts/check-pack.sh bike-rentals '{"rentals.base_url":"https://api.bikes.example"}'
zip -r bike-rentals.zip bike-rentals
openneko pack upload bike-rentals.zip
openneko secrets set pack.bike-rentals RENTALS_API_TOKEN
openneko pack install bike-rentals --input rentals.base_url=https://api.bikes.example
```

Then:

1. Open **Admin → Settings → Packs → Bike rentals → Manage bike rentals**.
   Check that the health card shows "Changes available".
2. Turn on the policy **Bike rental changes** on the admin rules page.
3. In a chat, ask "Raise the day rate of CITY-07 to 24 euro". Check that the
   approval card names the bike `CITY-07` and shows the old and new rates in
   euro.
4. Approve the change. Check the new rate in the booking system.
5. Ask "Undo that change". Approve the undo and check the old rate.

## Test and contribute

The pack check does not prove that the system accepts the calls. Before you
ship a pack:

1. Run the pack check after each step.
2. Install the pack on a test OpenNeko. Review the settings, the plan and the
   readiness.
3. Run each saved query, metric, workflow and watcher against the real
   system. Check the stored results, not only the HTTP status.
4. For each write, check the system, the receipt, the approval card, the
   check after the write, and the undo. Use test records.
5. For personal OAuth, use two people who are not admins. Check that each sees
   only their own account, and check refresh, reconnect and disconnect.
6. Try an upgrade from the last version, with a changed installed artifact.

For a code change in the pack loader, run `go test ./internal/packs` and
`go test -run Pack ./internal/webfront` in `apps/openneko`. A skipped test is
not a pass.

The pack's Git source is the source of truth. Work chat can change an
installed workflow or skill, but it does not write the change back to the
pack. To share a change, put it in the pack's files, raise the version, and
open a pull request. Built-in packs live in `packs/` in this repository. A
built-in change reaches people in the next OpenNeko release.

## Field reference

### Manifest fields

| Field | Type | Notes |
| --- | --- | --- |
| `apiVersion` | text | `openneko.app/v1` |
| `kind` | text | `SolutionPack` |
| `metadata.id` | slug | Lowercase letters, digits and `-` |
| `metadata.name` | text | Display name |
| `metadata.version` | semantic version | Such as `1.2.0` |
| `metadata.publisher`, `metadata.category` | slug | |
| `management.label`, `management.page` | text, path | Both required in `management` |
| `compatibility.databases[]` | `engine`, `versions` | `engine`: `mariadb`, `mysql`, `postgres` |
| `inputs[]` | object | `key`, `type`; optional `label`, `required`, `default`, `values`, `valueLabels`, `discover`, `description`, `upgradeChoice` |
| `secrets[]` | object | `key`, `purpose`; optional `label`, `required` (default `true`) |
| `oauth[]` | object | See [Connectors](#connectors) |
| `channels` | list | `slack`, `telegram`, `hud`. Ignored |
| `service` | object | `access[]`; optional `label`, `events[]` |
| `permissions.network` | host list | |
| `permissions.review` | map | Key: a lowercase word in camel case |
| `controls`, `probes` | path | |
| `artifacts.graphjin` | object | `sources`, `relationships`, `specs[]`; optional `savedQueries` |
| `artifacts.metrics`, `.workflows`, `.watchers`, `.actions`, `.policies` | path | Folders |
| `artifacts.skills` | path list | Required. Use `[]` for none |
| `health.readiness` | map of name lists | Required. Use `{}` for none |

### OAuth connection fields

| Field | Required | Notes |
| --- | --- | --- |
| `key` | yes | Slug |
| `providerLabel` | yes | The name of the connection |
| `scope` | no | `user` or `deployment` (default) |
| `experience` | no | `description`; optional `setupInstructions`, `helpUrl` |
| `authorizationUrl`, `tokenUrl`, `userInfoUrl` | yes | HTTPS, on declared hosts |
| `clientIdInput` | yes | A declared input |
| `clientSecret`, `accessToken`, `refreshToken` | yes | Declared secrets |
| `scopes` | yes | One or more |
| `authorizationParams` | no | Extra consent parameters |
| `accountIdField`, `accountLabelField` | no | Defaults `sub`, `email` |

### Artifact fields

| Artifact | Required fields | Optional fields |
| --- | --- | --- |
| Source file | `sources[]` with `name`, `kind` | See [Sources](#sources) |
| Relationships | `key`, `targetRef`, `source`, `relationships[]` | |
| Metric | `key`, `targetRef`, `title`, `description`, `role`, `chartHint`, `unit`, `directionGood`, `cadence`, `calculationNote`, `execution` (`mode: saved_query`, `source`, `query`, `result`, `freshnessSeconds`) | `execution.variables` |
| Workflow | `key`, `targetRef`, `name`, `description`, `enabled`, `status: active`, `goal`, `schedule`, `outputContract` (`kind`, `required[]`) | `networkHosts` |
| Watcher | `key`, `targetRef`, `name`, `description`, `workflow`, `enabled`, `query`, `valuePath`, `operator`, `threshold`, `cadenceSeconds`, `debounceSeconds`, `cooldownSeconds`, `severity`, `dedupeKey` | `readinessSignals`, `variables` |
| Policy | `key`, `targetRef`, `name`, `description`, `appliesToKinds`, `appliesToScopes`, `mode`, `priority`, `enabled`, `allowedTargets`, `limits` | `modeInput`, `approverRole` |
| API action | `key`, `targetRef`, `kind`, `description`, `readiness` (`capability`, `unavailableReasons`), `inputSchema`, `adapter` (`kind`, `source`, `spec`, `operations`, `ambiguousOutcome`, `retry`) | `label`, `example`, `bodyChecks`, `targets`, `adapter.lockedBody` |
| Change set action | `key`, `targetRef`, `kind`, `description`, `domain`, `readiness` (`capability`, `domain`, `unavailableReasons`), `inputSchema`, `adapter` | See [Change sets](#change-sets) |

The check also accepts an older form of an API action with one operation and
`preconditionQuery`, `mutationQuery` and `reconciliationQuery`. Use
`operations` for a new pack.

### Change set operation fields

| Field | Required | Type |
| --- | --- | --- |
| `operationId` | yes | text |
| `mutationRoot` | yes | GraphQL name |
| `defaultClass` | yes | `1` or `2` |
| `entityType` | yes | text |
| `reversible` | yes | boolean |
| `recordLabel` | yes | text, at most 40 characters |
| `readPath`, `reread` | no | path that starts with `/` |
| `readRoot`, `readOperationId` | no | GraphQL name, text |
| `bodyKey`, `entityIdField`, `inverseOperation` | no | text |
| `numericPathParams` | no | text list |
| `resultMode` | no | `sync`, `async_bulk` |
| `effect` | no | `create`, `update`, `delete` |
| `identity` | no | `pathParam`, `bodyField`, `label` |
| `omitPath` | no | boolean |
| `lookup` | no | `label`, `keys[]`, `collection`, `query[]` (`name`, `value`) |
| `confirm` | no | `ignore[]`, `map`, `rules[]` |
| `expect` | no | list of `{set, fromPath}` or `{set, read: {path, param, from, field, add}, otherwise}` |
| `async` | no | `idFields[]`, `statusPath`, `listFields[]`, `statusFields[]`, `terminal[]`, `success[]`; optional `timeoutSeconds` |
| `units` | no | map of field to `{unit, currencyInput, currencyField, unitBy, in[]}` or `{unit: date}`; `in` items are `{list, key, codes[], labels, none}` |
| `bodyFields` | with a money unit | the only fields that the body may hold |
| `noMoney` | no | fields that carry no money; OpenNeko does not check inside them; never a field of `units` |

### Probes file fields

| Entry | Required fields | Optional fields |
| --- | --- | --- |
| `probes[]` | `id`, `source`, one of `builtin`, `sql`, `http` | `params`, `input`, `detect`, `tables`, `expect`, `withinSeconds`, `match`, `rename`, `output`, `outputs`, `discover`, `remember`, `messages`, `soft` |
| `gates[]` | `name`, `source`, `parts[]` (`name`, `path`), `missingAuth`, `readyStatus`, `otherwise`, `unreachable` | `base`, `reasons`, `disabled`, `overall`, `check`, `messages`, `parts[].enabledInput` |
| `canaries[]` | `id`, `query`, `path`, `expect`, `fail` | |
| `doctor[]`, `canaryCheck` | `id`, `ready` | |

## Troubleshooting

The pack check names the file and the field. This table explains the most
common errors.

| The check says | What it means | What to do |
| --- | --- | --- |
| `unrecognized key(s): <name>` | A field is not in the schema | Remove the field, or fix its spelling. See the [field reference](#field-reference) |
| `OpenNeko no longer reads these fields: …` | A new pack holds `compatibility.openneko`, `compatibility.graphjin`, `compatibility.applications`, `health.requiredPreflight`, `health.postInstall`, `health.postWriteCanary`, or a workflow or watcher `activation`. Nothing reads them | Remove the fields |
| `<field>: required` | A required field is missing | Add it. `inputs`, `secrets`, `artifacts.skills` and `health.readiness` are required, also when empty |
| `The change operation '<name>' needs a record label.` | A change set operation has no `recordLabel` | Add a business noun, such as `recordLabel: day rate` |
| `adapter.kind: expected one of …` | The action adapter kind is not a known kind. The check reads the adapter kind first and then checks the action against the form of that kind | Use `changeset`, `changeset_undo`, `handoff` or `graphjin_api_operation` |
| `pack directory and metadata.id must match` | The top folder of the archive has another name than `metadata.id` | Rename the folder to the pack id |
| `lstat …/<folder>: no such file or directory` | The manifest names a folder or file that does not exist | Make the folder, or remove its entry |
| `uses the kind <kind>, which OpenNeko keeps for its own actions` | The action kind is a core kind | Start the kind with the pack id |
| `currencyInput must name a declared input` | A money unit names an unknown input | Declare the input, or fix the key |
| `a date unit takes no other setting` | A `date` unit has a currency, `unitBy` or `in` | Keep only `unit: date` |
| `moves money, so it must list its bodyFields` | An operation with a money unit has no `bodyFields` | List the fields that the body may hold |
| `give key and codes together` | An `in` item has `key` without `codes`, or the reverse | Give both, or neither |
| `labels, none, clear and baselines need a key` | An `in` item has `labels`, `none`, `clear` or `baselines` without `key` | Add `key` and `codes`, or remove them |
| `with.<code> needs key, clear and a listed code` | A `with` entry names a code outside `codes`, or the item has no `key` or `clear` | Name a listed code, and add `key` and `clear` |
| `fieldLabels.<field> must name a field in noMoney` | A field label names a field outside `noMoney` | Add the field to `noMoney`, or remove the label |
| `baselines.<code> must pair a listed code with another money field or code` | A baseline names a code outside `codes`, or a field that is not money | Name a listed code and a money field of the same record |
| `capRules[n].cap must name a declared cap` | A cap rule names an unknown cap | Add the cap to `caps` |
| `caps the percent field <field> and needs a block at 90 or less` | A `ceiling` rule on a field of unit `percent` has no `block`, or its block is above 90 | Add `block: {atLeast: 90, message: …}` or a lower value |
| `must be plain text without markup, links or templates` | A page text holds `<`, `>`, `://` or `{{ }}` | Write plain words |
| `names no known check` | A body check name is wrong | Use a name from [Body checks](#body-checks) |
| `label: too long` | An action label has more than 80 characters | Write a short verb phrase |
| `pack templates must occupy the complete value` | A template has text before or after it | Put the whole value in one input |
| `missing pack template input <key>` | A template names an input with no value | Declare the input, or give it a default or a value |
| `pack credentials must use declared secret references` | A password, token or key value is not a secret template | Use `"{{secret.<key>}}"` |
| `has an invalid DeepORG API operation` | A `mutationRoot` is not a GraphQL name, or does not start with the executor's `root_prefix` | Start the name with `root_prefix` |
| `cannot expose read operation <id> as a mutation` | An action names a GET operation | Name the write operation |
| `references missing OpenAPI operation` | The `operationId` is not in the spec | Fix the id or add the operation to the spec |
| `references spec <name> outside source <source>` | `adapter.spec` is not the spec file of the source | Use the file name of the source's `openapi`, without the extension |
| `unsupported pack readiness check <name>` | A health name is neither built in nor a probe id | Use a probe id or a built-in check |
| `may set read_only to false only when requesting write or delete capability` | `read_only: false` with no write capability | Add `api.write: true`, or set `read_only: true` |
| `writes to <name>, which is not an API source` | A change set names a database source | Use an API source |
| `does not sign in with a bearer token or an API key in a header` | The change set source has no `auth`, or its `api_key` goes in the query | Use `bearer`, or `api_key` with `key_in: header` |
| `probe <id> must name a declared api source` | An HTTP probe or a gate names a database source, or an unknown one | Name the API source |
| `required pack input <key> is missing` | A required input has no value at review | Give it with `--input`, or add a default |
| A change set action installs blocked with `unsupported_adapter` | No gate matches `readiness.capability` on the action's source | Add a gate with that name on the same source |
| A change fails with "has no access token" | The token or key of the change set source has no value | Add the secret in the pack settings |
| `yaml: … did not find expected ',' or '}'` | A flow mapping such as `{ path: /a?b=1 }` holds a sign that breaks it | Write the mapping in block style |
