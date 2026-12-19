# Authoring solution packs

A solution pack bundles sources, API specifications, saved queries, metrics,
workflows, watchers, actions, policies, and skills for an application or business
use case. OpenNeko installs these artifacts through the shared pack lifecycle.
Packs that need connectors ship their own declarations and specifications.
OpenNeko has no separate plugin system; channels and sign-in are built in.

For operator commands, see [INSTALL.md](INSTALL.md#solution-packs-and-skills) and `openneko pack --help`.
For contributing code, see [CONTRIBUTING.md](CONTRIBUTING.md).

## Start from an example

- [Service health](apps/openneko/internal/packs/testdata/service-health/pack.yaml) is a small
  custom pack with an API connector, query, metric, workflow, watcher, and skill.
- [Magento](packs/magento/pack.yaml) is the first-party commerce pack. Its
  [README](packs/magento/README.md) explains application-specific prerequisites.
- [Google Workspace](packs/google-workspace/pack.yaml) shows customer-owned
  per-user OAuth, REST reads, and generic governed API actions.
- [Resend](packs/resend/pack.yaml), [Slack](packs/slack/pack.yaml),
  [Shopify](packs/shopify/pack.yaml), and
  [Parallel web search](packs/parallel-search/pack.yaml) replace the former
  action plugins with API-key sources. Resend shows all three
  [action safety fields](#action-safety-fields).

Use the small example for read-only custom packs. Use Google Workspace as the
reference for generic REST writes. Magento uses additional commerce-specific
action contracts for change sets and reconciliation.

## Directory layout

The manifest declares artifact paths, so directory names below are conventions,
not implicit discovery rules. All declared paths must exist and stay within the
pack root. Omit artifact paths for types the pack does not use. A declared empty
directory must still exist in the archive.

For a skills-only pack, declare `artifacts: { skills: [skills/my-skill] }`. Omit
`artifacts.graphjin` and `compatibility.graphjin`; `compatibility.applications`
and `compatibility.databases` can be empty arrays. Use empty health-check arrays
and an empty readiness map. This pack needs no data connection or DeepORG
configuration. DeepORG artifacts require DeepORG compatibility declarations.

To remove all DeepORG artifacts from an installed pack, uninstall it first.
This stops access through its owned sources before a new version is installed.

```text
my-pack/
├── pack.yaml
├── README.md
├── graphjin/
│   ├── sources.yaml
│   ├── relationships.yaml
│   ├── specs/
│   │   └── my-api.yaml
│   └── queries/
│       └── health.gql
├── metrics/
│   └── health.yaml
├── workflows/
│   └── review.yaml
├── watchers/
│   └── unhealthy.yaml
├── actions/
├── policies/
└── skills/
    └── my-pack-review/
        └── SKILL.md
```

YAML artifact directories accept `.yaml` and `.yml`; saved queries accept `.gql`
and `.graphql`. Each skill has an explicitly listed directory and `SKILL.md`.

## Manifest

Copy a working `pack.yaml` and edit these sections:

| Section | What to declare |
| --- | --- |
| `apiVersion`, `kind` | `openneko.app/v1` and `SolutionPack` |
| `metadata` | Stable lowercase-slug `id`, display `name`, semantic `version`, lowercase-slug `publisher` and `category` |
| `compatibility` | DeepORG versions, supported application editions/versions, and database engines/versions. `compatibility.openneko` is optional; OpenNeko does not check it |
| `inputs` | Named settings with a type: `string`, `url`, `integer`, `enum`, `timezone`, or `boolean`; defaults and required values as appropriate. An input can declare an `upgradeChoice` ([Upgrade choice](#upgrade-choice)) |
| `secrets` | Secret keys, purpose, and whether required; never credential values |
| `oauth` | Connection scope, provider label, setup/help copy, OAuth endpoints, input and secret references, account identity fields, and consent scopes |
| `channels` | Optional built-in channel names: `slack`, `telegram`, `hud`. Accepted for older packs; it does not turn a channel on ([Channels](#channels)) |
| `management` | Optional label and page file of the pack's management page |
| `permissions.network` | Every host used by OAuth and the pack's API sources |
| `permissions.review` | Optional lines for the review card, by key. A line replaces the line that OpenNeko writes for the same key |
| `controls` | Optional path to a controls file: the change domains, the operations that a person must finish, the reviewed attributes, the caps and their rules, and the runtime values of metrics and watchers. See [Controls, caps and automatic rules](#controls-caps-and-automatic-rules) |
| `probes` | Optional path to a probes file: the checks that OpenNeko runs on the pack's sources before an install and in the doctor ([Probes, gates and canaries](#probes-gates-and-canaries)) |
| `artifacts` | Source/relationship files, spec paths, query and YAML directories, and skill directories |
| `health` | Required preflight checks, readiness groups, post-install steps, and post-write canaries |

Custom inputs should have defaults or be supplied by the installer. A probe can
discover an input value ([Probes, gates and canaries](#probes-gates-and-canaries)).
A health check name must name a built-in check or a check in the probes file.

The [manifest schema](apps/openneko/internal/packs/manifest.go) is the authoritative field
reference. Unknown manifest fields are rejected.

### Upgrade choice

An `enum` input whose values hold `ask` and `auto` can declare
`upgradeChoice` with a `question` and a `line`. Use it when a policy names the
input in `modeInput` and an earlier pack version installed that policy in auto
mode. OpenNeko then asks the admin once, on the admin rules page, when the policy
is in auto mode and the install has no value for the input. The admin's answer
sets the policy mode and goes into the install's settings.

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

## Artifacts and stable identities

Structured metrics, workflows, watchers, actions, and policies declare `key` and
`targetRef`. For example, a metric can use `key: metric.health` and
`targetRef: my-pack.healthy`. Keep identities stable across versions: the installer
uses them to track ownership and changes. Namespace installed targets to avoid
collisions with other packs or operator-created artifacts.

| Artifact | Authoring guidance |
| --- | --- |
| Sources | Declare API connectors or references to administrator-owned database sources in `sources.yaml`. |
| Relationships | Declare DeepORG relationships in the manifest's relationship file; use the example's empty declaration when none are needed. |
| OpenAPI specs | Describe the provider's actual paths, HTTP methods, parameters, bodies, and responses. Use local references. |
| Saved queries | Give queries stable filenames. Metric execution refers to the query name without its extension. |
| Metrics | Define presentation, cadence, source, saved query, result extraction, and freshness. See the [example metric](apps/openneko/internal/packs/testdata/service-health/metrics/health.yaml). |
| Workflows | Define a goal, output contract, and optional schedule with a timezone input. A workflow may declare `networkHosts` for read-only external requests; the agent's web tool in that workflow reaches only those hosts. See the [example workflow](apps/openneko/internal/packs/testdata/service-health/workflows/health.yaml). |
| Watchers | Reference a workflow artifact key and define a query, value path, threshold, cadence, debounce, cooldown, and severity. |
| Skills | Write Markdown instructions with `name` and `description` frontmatter. Explain data sources, expected outputs, and permitted actions. |
| Actions and policies | Use `graphjin_api_operation` for reviewed REST writes. Group named operations by action kind and add a matching policy. Write policies install disabled. Give each action kind a name that starts with the pack id, such as `shop.refund`. OpenNeko keeps these kinds for its own actions and refuses a pack that uses one: `send_webhook`, `graphjin.api_mutation`, `code_create_issue`, `code_draft_patch`, `group_admin`, `user_admin`, `channel_admin`, `data_source_admin`, `source_config_admin`, `eval_send_notice`. A policy can name an `enum` install input in `modeInput`; when the admin picks `ask` or `auto` for it, the rule takes that mode, and any other value keeps the file's `mode`. See [Action safety fields](#action-safety-fields). |

### Action safety fields

A `graphjin_api_operation` action can declare three checks:

- `targets`: payload fields that hold the action's targets, as dot paths such
  as `body.to`. With `as: email_domain` the policy engine reads each
  address's domain, so a policy's `allowed_targets` can limit recipients.
- `adapter.lockedBody`: body fields the agent cannot choose. Each one is set
  from a pack input and replaces any value in the payload, for example
  `from: { input: from_address }`.
- `idempotencyHeader` on an operation: a header that the API spec declares,
  such as `Idempotency-Key`. The runtime sends the action request id in it,
  so a retried request cannot act twice.

```yaml
targets:
  fields: [body.to, body.cc, body.bcc]
  as: email_domain
adapter:
  kind: graphjin_api_operation
  lockedBody:
    from: { input: from_address }
  operations:
    send:
      operationId: sendEmail
      mutationRoot: resend_send_email
      idempotencyHeader: Idempotency-Key
```

See the [artifact schemas](apps/openneko/internal/packs/artifacts.go) for exact fields
and the [bundle loader](apps/openneko/internal/packs/bundle.go) for identity and reference
validation. Avoid renaming a query file or skill casually: filenames and skill
names participate in artifact identity.

### Message bodies

OpenNeko checks the `body` of every pack action when the action is proposed
and again before it runs. First it runs the checks that the action declares in
`bodyChecks`, in their order. Then it runs the core checks on every pack
action. A declaration adds checks; it cannot turn off a core check.

The core checks refuse a body when:

- a field such as `image_url`, `icon_url`, `thumbnail_url` or `logo_url` holds
  a URL that the receiver fetches;
- a link in the form `<https://host/path|text>` does not show its host in its
  text;
- a `raw` field, at any depth, holds an email message whose HTML part loads a
  URL or hides a link's host, or that holds an attachment;
- HTML in any text field loads a URL or hides a link's host.

### Body checks

`bodyChecks` is a list on a `graphjin_api_operation` action. Each item names
one `check` and its settings. A field is one body field name, such as `html`.
Word settings take plain words: letters, digits, spaces and hyphens.

| Check | What it does | Settings |
| --- | --- | --- |
| `fetchedFields` | Refuses a field, at any depth, that the receiver fetches from a URL, and an object whose `type` is a fetched block. | `fields`; optional `blockTypes`, `receiver` |
| `linkText` | Refuses a `<url\|text>` link whose text hides its host. It runs as a core check too; name it to run it earlier. | none |
| `linksOnly` | Refuses every URL in the named fields, except the `url` of an object whose `type` is in `links`. That URL must be http, https or mailto. With `textShowsHost: true`, the object's `text` must show the host. | `fields`; optional `links` (`type`, `textShowsHost`) |
| `switchOff` | Sets the named fields to `false`, for example link previews. With `when`, only when that field is in the body. | `fields`; optional `when` |
| `textLimit` | Refuses a text field longer than `max` characters. | `field`, `max`; optional `label`, `owner` |
| `listLimit` | Refuses a field that is not a list of texts, a list longer than `maxItems`, or an item longer than `maxItemLength`. | `field`, `maxItems`, `maxItemLength`; optional `item`, `items`, `owner` |
| `noAttachments` | Refuses a body that holds one of the named fields. | `fields`; optional `receiver`, `noun` |
| `safeHTML` | Reduces each named field to safe HTML: text, headings, lists, tables and links. A link that hides its host gets the host after it. | `fields`; optional `noun` |
| `mimeMessage` | Checks each named field, at any depth, as a base64url email message, like the core `raw` check. | `fields` |
| `channelReplyRule` | Applies the org's answer rule of a built-in channel to the place in the named field. Data goes to a group chat only where the rule lets answers go. | `channel` (`slack` or `telegram`), `field` |

The words go into the refusal message. For example, `receiver: Slack` gives
"which Slack fetches", and `label: search objective` with `owner: search`
gives "the search objective has 501 characters; a search needs at most 500".

```yaml
bodyChecks:
  - check: noAttachments
    fields: [attachments]
    receiver: Resend
    noun: email
  - check: safeHTML
    fields: [html]
    noun: email
```

OpenNeko refuses an action that names a check it does not know. A built-in
pack's checks also hold for an action that an older version of that pack
stored.

### Action label

`label` on an action is the short name that the approval card shows, such as
`Send an email`. Without it, the card makes a name from the action kind.

### Change sets

A `changeset` action changes many records of an API source as one approved set.
OpenNeko reads each record before the change and stores that image. Before the
write it reads the record again; when the value changed, it stops that row. After
the write it reads the record and checks the declared values. An undo makes a new
draft with the old values, and a person approves it like any change.

The adapter names an API source of the pack. A changeset cannot name a database
source: OpenNeko writes only to API sources, and only after approval. Writes go
through DeepORG. Reads go to the source's `base_url` only, through the egress
guard, with the bearer token that the source's `auth` names from the pack's
secrets. A read does not follow a redirect.

| Adapter field | What it does |
|---|---|
| `source`, `spec` | The API source and its spec. The source's `executor.root_prefix` starts each `mutationRoot` |
| `readPrefix` | Text before each read path, such as `/rest/{{store_code}}`. `{{input}}` takes a pack input |
| `pathDefaults` | Path values that each write gets, from pack inputs |
| `roles` | The DeepORG role for each risk class: `"1"` after a person approves, `"2"` for automatic changes |
| `receipt` | A query that OpenNeko runs after the change, with read rights only. `name` is the key in the result; `field` is the list to keep. The query is one read query with no variables, fragments or directives. Each root field must be a table that a database source of the pack lists in `allowlist.tables`. OpenNeko refuses a pack whose receipt breaks these rules |
| `minimizePreview` | Show only attribute names and hashes in the preview, for personal data |

Each operation must declare `recordLabel`: the business name of one record,
such as `base price` or `page`. The approval card names the record from the
lookup keys, the record that OpenNeko reads, or the path values. When these
give no name, the card shows the label, such as "1 base price". The card never
shows the record reference that the agent wrote.

Each operation can declare:

| Operation field | What it does |
|---|---|
| `readPath` | The GET path that reads one record. `{name}` takes a path value of the row |
| `bodyKey` | The body field that holds the new record |
| `entityIdField` | The reply field that gives the id of a new record |
| `effect` | `create` reads no record before the write. `delete` passes when the record is gone |
| `inverseOperation`, `reversible` | The operation that undoes this one |
| `identity` | A body field that must equal a positive path value, and a record that must exist |
| `omitPath` | Send the write without path values |
| `lookup` | Find one record by key fields with query parameters. `{n}` is the key number, `{key}` the key name and `{value}` its value |
| `async` | The write returns a reference. OpenNeko polls `statusPath` until each item has a `terminal` status; `success` lists the good ones |
| `reread` | Read this path after the write; `{result}` is the number that the write returned |
| `expect` | Set a field of the expected record from a path value (`fromPath`) or from a second read (`read`), with `otherwise` when the `from` field is empty |
| `confirm` | How the read after the write proves the write |
| `units` | The unit of each field that the change sets, for the approval card and the activity. `unit` is `money`, `percent` or `count`. A money field takes its currency from a pack input (`currencyInput`) or from a field of the same record (`currencyField`). `unitBy` picks another unit from the value of a field of the record. Fields in a list, such as a list of prices, use the same names. With no known currency, the card shows the plain number |

A `confirm` block has `ignore` (fields to skip), `map` (a value that the source
shows under another name) and `rules`. Every rule must pass. With no rules, the
record must contain every expected value. When the body is a list, the record
must contain each item only for an operation with a `lookup`. For any other
operation, a list body does not confirm.

| Rule | Passes when |
|---|---|
| `contains: true` | The record contains every expected value |
| `equals: {read, expected}` or `equals: {read, value}` | The record field equals the expected field or the value |
| `notEquals` | The same check fails |
| `anyOf` | One of the listed rules passes |
| `anyItem: {read, field}` | One item of the list `read` has the expected text in `field` |
| `eachItem: {read, expected, keys}` | Each expected item has a match in the list `read` on all `keys` |

A `changeset_undo` action finds the inverse operation in the pack's other
changeset actions. It takes `changeset_id`, or `entity_ref` for the latest
applied change of one record, or neither for the latest applied change. With
neither, and recent changes of different records, OpenNeko lists those changes
and asks which one to undo. It takes only changes of its own pack that the
person may see. `idempotency_key` is optional. A change that a pack can undo
reports so in its result.

### Handoffs

A `handoff` action stores evidence for a person and never runs the change. Use
it for work that a person must finish outside OpenNeko, such as a refund. The
adapter lists its `handoffKinds`. The request gives `handoff_kind`,
`entity_ref`, `draft` and `evidence`; OpenNeko refuses a kind that the adapter
does not list. The result tells the person to finish the work in the place that
`completeIn` in the controls file names.

A `changeset`, `changeset_undo` or `handoff` adapter can list `legacyKinds`:
the old adapter names that stored actions of an earlier pack version still
carry. OpenNeko runs a stored action with such a name as the adapter that lists
it. A name that both a `changeset` and a `changeset_undo` list runs as the undo
when the stored action has no operations. Only built-in packs supply these
names.

### Activity

The `activity` section of the controls file gives the words that a person reads
in the list of recent changes and handoffs.

| Field | What it does |
|---|---|
| `app` | The name of the system, such as `Store` |
| `areas` | The label of each domain. `*` is the label of a domain with no entry |
| `changes` | The text for each kind of change. OpenNeko uses the first entry that matches |
| `fallback` | The text for a change that no entry matches |
| `handoffArea` | The area label of a handoff |
| `handoffs`, `handoff` | The `title` and `description` of each handoff kind, and of any other kind |
| `readiness` | The text for each readiness reason. `unknown` is the text for a reason with no entry |

A `changes` entry matches on `domains`, `operationPrefix`, `operationContains`
and `rowField` (a field in a row), or on any entry of `anyOf`. Its texts are
`request`, `completed`, `completedMany`, `reverted`, `revertedMany`,
`completedText`, `revertedText` and `state`. A text can hold `{items}` (the
count with `noun` or `nouns`), `{area}` and `{areaLower}`.

### Controls, caps and automatic rules

A changeset needs the pack's controls file. When the file or its `capRules` is
missing, OpenNeko refuses to prepare the change.

| Controls field | What it does |
|---|---|
| `domains` | The change domains, each with a risk class and a default state |
| `handoffOnly` | Patterns of operations that a person must finish outside OpenNeko |
| `completeIn` | The place where a person finishes such an operation, such as `Store Admin` |
| `classifications` | The reviewed attributes, each with a risk class and a category. An attribute that nobody reviewed needs a person |
| `structuralKeys` | Body keys that only hold other attributes |
| `attributePairs` | A `name` and `value` field pair that sets one attribute, such as `{attribute_code, value}` |
| `caps` | Each cap with its `key`, `default` and optional `input`. The administrator can change the values later |
| `capRules` | The checks in order. Each names a `cap` and can limit itself to `domains` or skip `skipOperations` |
| `autoRules.dailyCap` | The cap that limits automatic changes in one day. Without it, no change runs automatically |
| `readinessHints` | A short next step for each readiness reason. `openneko pack status` shows it beside a blocked capability |
| `metricRuntime`, `watcherVariables` | Values for the pack's metrics and watchers. `{$probe: name, default}` takes a probe output, `{$input: key, default}` an input |

| Rule kind | What it checks |
|---|---|
| `rows` | The number of rows in the change |
| `delta` | The percent change of each `fields` value. A larger change needs a person (risk class 1) |
| `ceiling` | The largest new value of `fields`. With `block`, a value at or above `atLeast` stops the change (risk class 0) |
| `date_span` | The days from `from` to `to`, after the new values of `merge` go over the old record. `required` is the text when `to` is empty |
| `exposure` | The projected exposure that the request gives |

A `ceiling` rule on a cap whose key ends in `Percent` must have a `block` with
`atLeast` at 90 or less. OpenNeko also stops a change at 90 or more on such a
cap, whatever the pack declares.

A message can hold `{cap}`, and a `delta` message also `{delta}`. An automatic
rule stops itself when it reaches its daily cap, and an administrator must turn
it on again.

An administrator reads and changes the controls at
`/api/v1/admin/packs/{packId}/controls`. Only an administrator can use it. A
read gives the domains with their caps and readiness, the automatic rules, the
recent change sets and handoffs, and the activity. A change sends one `action`:

| Action | What it changes |
|---|---|
| `update_domain` | Turns a domain on or off, turns automatic changes on or off, or sets caps. The domain and each cap must be ones that the controls file declares. Only a domain with risk class 2 can run changes automatically |
| `create_rule` | Saves an automatic rule for a domain that runs changes automatically. The action must be one of the pack's actions in that domain. The daily cap cannot pass the domain's `autoRules.dailyCap` value |
| `set_rule_status` | Turns one rule on or off |

OpenNeko refuses any other action, domain or cap.

## Connectors and credentials

A custom API source can declare bearer authentication like this:

```yaml
sources:
  - name: my_pack_api
    kind: api
    base_url: "{{my-pack.base_url}}"
    openapi: graphjin/specs/my-api.yaml
    auth:
      type: bearer
      token: "{{secret.my-pack.api_token}}"
```

For a provider that expects an API key, send it in a named header or query
parameter. `key_in` accepts `header` (the default) or `query`. Prefer a header,
because a query value can appear in provider and proxy logs:

```yaml
    auth:
      type: api_key
      key_name: Api-Key
      key_in: header
      key_value: "{{secret.my-pack.api_token}}"
```

Declare `my-pack.base_url` in `inputs` and `my-pack.api_token` in `secrets`, with
purpose `graphjin_api_auth`. The installer supplies configuration and resolves
secret references through the encrypted secret store. Keep credentials out of
Git, archives, skills, and example payloads.

Probes and change reads check the address of `base_url` after DNS, when they
connect. They never reach a link-local address, such as a cloud metadata
service. They reach a loopback or private address only when `base_url` starts
with an input that has no `default`, so that an admin typed the address. A
probe `match` keeps at most 200 characters.

Install and upgrade apply the same rule to the `base_url` that core gives
DeepORG. A cloud metadata name or address, a link-local address and a number
host such as `2130706433` stop the install. A loopback or private address, or
a `localhost` name, stops it unless an admin typed the whole host.

For OAuth, declare the connection and its credential references as described
below. Packs do not implement callback handlers, token storage, or refresh code.

API sources may request write or delete access. Each operation still needs a
pack action and policy. Write policies install disabled, so installing a pack
does not enable mutations. Packs do not use executable connectors for OAuth.

A generic REST action names its API source, OpenAPI spec, approved operation IDs,
and stable GraphQL mutation roots. At execution, the action accepts only a named
declared operation plus `path`, `query`, and `body` objects. OpenNeko sends that
complete reviewed payload through a short-lived `pack_api_executor` role. Read
operations are never exposed as mutations. See the
[Google Workspace actions](packs/google-workspace/actions) for complete examples.

Database source references require an existing read-only source binding and an
organization DeepORG data source. Run `openneko pack review --help` for the
`--source-id`, `--bind` and `--secret-ref` options.

### A database source with its own connection

A database source can hold its own connection and a list of the tables that it
may read:

```yaml
  - name: shop_reports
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
    blocklist:
      tables: [admin_users]
      columns: [orders.secret_code, password_hash]
```

- `allowlist.tables` lists the tables that people and agents can read. OpenNeko
  reads the table list of the database at install. It exposes only the listed
  tables that the database has, and blocks every other table.
- `allowlist.probe_tables` lists the tables that only a probe reads. People and
  agents cannot read them.
- `blocklist.tables` blocks a table, also when the allowlist names it.
- `blocklist.columns` blocks columns. `orders.secret_code` blocks the column on
  one table. A name without a table blocks the column on every table.
- `table_prefix` is the prefix of every table name in the database. Use an input,
  so that a probe can find the prefix.
- Saved queries use the table names of the allowlist, without the prefix.

A pack with an allowlist needs the DeepORG whose config folder OpenNeko manages.
OpenNeko refuses a DeepORG that it reaches only through its API, because the
table and column blocks go in the config folder. The table list and the probes
work with MySQL and MariaDB sources only.

### More API source fields

- `extra_specs` adds more OpenAPI specs to the same source. Each entry names a
  bundled spec in `openapi`. `hidden_operations` lists operations that DeepORG
  must not expose.
- `executor` names the roles that may run the source's write operations.
  `roles` gives each role a `name` and a `comment`. A role with `classes` runs
  only the operations whose `defaultClass` is in the list. A role without
  `classes` runs every operation. `root_prefix` is required. It is the part
  that DeepORG adds before each operation name; OpenNeko removes it from the
  exposed name.
- An optional secret with no value turns off the source's authentication. The
  source is then view only.

## Probes, gates and canaries

A probes file tells OpenNeko how to check the pack's sources. Name the file in
`probes` in `pack.yaml`. OpenNeko runs the checks before each install, configure
and upgrade, and again in the doctor. A failed check stops the install and shows
its message. Write each message for an operations person: say what is wrong and
what to do next.

OpenNeko opens database sources read only. It refuses a check that writes. An
HTTP check reaches only the address of a declared API source, or the "www." form
of that address after a redirect. It does not reach link-local, multicast or
unspecified addresses.

### Probes

Each probe names a `source` and does one of these things:

| Field | What it does |
|---|---|
| `builtin: read_only_grants` | Reads the account's grants. It fails when the account can change data |
| `builtin: database_version` | Reads the database version and checks it against `compatibility.databases`. `input` receives the database type |
| `builtin: table_prefix` | Finds the one table prefix for which every table in `tables` exists. `detect` names the table that shows a prefix. `input` holds the configured prefix and receives the found prefix |
| `sql` | Runs one plain `SELECT` from one table. Write the table as `{table:name}`; OpenNeko adds the prefix. The table must be in `allowlist.tables` or `allowlist.probe_tables` of the source, and not in `blocklist.tables`. The statement may not name a blocked column, use `*`, a join, a subquery, a comment or a variable. It may call only `COALESCE`, `IFNULL`, `NULLIF`, `LOWER`, `UPPER`, `TRIM`, `COUNT`, `MIN`, `MAX` and `SUM`. Each `?` takes the value of the input at the same place in `params`. A probe reads at most 1,000 rows and 1 MiB |
| `http` | Sends a GET to `path` on the API source. Set `auth: true` to send the source's credentials |

A probe can also:

- `expect: rows`: fail when the statement finds no rows.
- `expect: recent` with `withinSeconds`: fail when the first time value is older.
  With `soft`, the probe does not stop the install. The doctor shows it as a
  warning with the `ready` or `blocked` text.
- `match`: fail when the HTTP reply does not match the pattern. `output` keeps the
  match; `rename` changes a match to another text.
- `outputs`: keep rows (`rows`) or one column (the column name) under a name.
- `discover`: set inputs from key and value columns. An input with a value keeps it.
- `remember: true`: save the output in the install record.
- `messages`: the text for each failure. `{{name}}` inserts an input or an output.

### Gates

A gate checks access to the parts of an API source, one GET for each part. The
HTTP status gives each part a reason: `readyStatus` means ready, `reasons` maps
other statuses, `otherwise` covers the rest and `unreachable` covers no reply.
`missingAuth` is the reason when the source has no credentials. A part with
`enabledInput` is off when that input is false. `overall` lists the reasons that
decide the source's own reason, first match first.

An action whose `readiness.capability` names the gate takes the reason of the
part in `readiness.domain`. The source and its specs take the overall reason. An
artifact with a reason other than `ready` installs blocked. `messages` gives the
doctor text for each reason, and `unknown` for no result.

### Canaries

A canary is a read through DeepORG after the install. `expect: rows` needs a list
at `path`. `expect: refused` needs DeepORG to refuse the read; use it to prove that
a blocked column stays blocked. A pack with canaries runs them in place of the
query preflight. `doctor` and `canaryCheck` give the doctor lines for a pass.

## Installation and configuration experience

OpenNeko renders pack settings from `inputs`, `secrets`, and `oauth`; a new
provider using these supported declarations needs no provider-specific settings
component. Give inputs useful `description` values and declare defaults and enum
choices where appropriate. Keep IDs and credential reference keys stable across
versions.

Built-in packs already ship with OpenNeko. Administrators select **Install** in
**Admin → Settings → Packs**, without uploading an archive. This records the pack
definition first; it does not activate external sources or install runtime
artifacts. The installed pack then exposes its declared configuration. Reviewing
and applying that configuration activates the pack through the shared lifecycle.
In particular, an administrator cannot configure a personal OAuth client for an
uninstalled pack. Custom packs retain the upload, review, and install flow.

### Install into any DeepORG

OpenNeko installs a pack into the DeepORG of the selected data connection,
including a DeepORG that the customer runs outside OpenNeko. For the DeepORG
that ships with OpenNeko, it writes the pack's sources, OpenAPI documents,
saved queries, and credentials to the stored config. For an outside DeepORG,
it sends them through that DeepORG's `gj_config` API, and DeepORG writes
them to its own config folder. An outside DeepORG needs:

- `production: false`, so it keeps changes made through its API.
- `config.read` and `config.write` capabilities, with `gj_config` open to
  OpenNeko.
- `secrets.keystore.key` set, for a pack that brings a credential. DeepORG seals
  the credential with it.
- DeepORG 3.21.0 or later, which accepts inline OpenAPI documents and
  `update_saved_queries`.

When that DeepORG has no auth, every caller is anonymous. OpenNeko then makes
pack API sources readable by anyone who can reach DeepORG, and keeps them
read-only: DeepORG does not grant writes to an anonymous caller.

For an optional management page, declare its label and its page file:

```yaml
management:
  label: Manage store operations
  page: page.yaml
```

The link appears after installation and configuration. It opens
`/admin/settings/packs/{packId}/manage`. The page file describes the page; it
holds no code. OpenNeko draws it with its own shared controls, layout,
accessibility and account states. Packs cannot ship UI components, HTML, CSS,
links or scripts. OpenNeko refuses a page file with an unknown field, an
unknown section kind, or text that holds markup, a web address or `{{ }}`.

```yaml
title: Store operations
description: Manage the installed pack's operational controls.
shortcuts:
  title: Use your pack
  items:
    - {place: chat, title: Ask about the store, text: Open a chat and ask how the store is doing.}
cards:
  - title: Store change access
    sections:
      - kind: domainControls
        eligible: Routine changes in this area can be automated.
        approvalOnly: An administrator must approve every change in this area.
        automatic: Routine changes can run automatically
        approval: Every change waits for approval
        autoLabel: Allow routine changes to run automatically
        summary: Up to {maxRowsPerChangeset} items per change.
        caps:
          - {key: maxRowsPerChangeset, label: Items per change}
          - {key: maxDiscountPercent, label: Discount (%), domains: [promotions]}
  - title: Health
    sections:
      - kind: checks
        items:
          analytics: {label: Reporting access, ready: OpenNeko can read the reports., notReady: OpenNeko cannot read the reports.}
```

The page starts with the pack's version and health, and ends with a card to
remove the pack. `shortcuts` adds links to core places: `chat`, `workflows`,
`actions`, `skills` or `runs`. Each card has a `title`, an optional
`description` and its `sections` in order. A section is one of these kinds:

| Section kind | What it shows | Its fields |
|---|---|---|
| `checks` | The health checks of the pack | `items` gives the `label`, the `ready` and `notReady` texts and the `readyStatus` and `notReadyStatus` badges per check id. `areaChecks` gives the same for each check id that starts with `prefix`; `{area}` in its `label` is the area label |
| `domainControls` | A switch, a switch for automatic changes and a form of caps for each domain | `eligible`, `approvalOnly`, `automatic`, `approval`, `autoLabel`, optional `enabledLabel`, `limitsLabel`, `summary` and `caps`. `summary` can hold `{capKey}` of a declared cap. Each cap names a declared `key`, a `label` and optional `domains` |
| `notice` | A box of text that a person must read | `title`, `text` |
| `autoRules` | The automatic rules and a form to add one | `title`, `description`, `areaLabel`, `unavailable` (the text when no domain runs changes automatically), `noArea`, `defaults` (`dailyCap`, `cooldownSeconds`) |
| `activity` | The recent changes and handoffs | `title`, `description`, `empty`, `limit`, `execution` (the text for `approval_required`, `controlled_automation_eligible` and `handoff_only`), `jobReference` |
| `handoffs` | The recent handoffs only | `title`, `description`, `empty` |

The domain labels come from `activity.areas` in the controls file. The buttons
of the page only change the pack's controls through the controls route, or run
the pack's health check, update and removal.

## Channels

Slack, Telegram, and the HUD surface are built into OpenNeko. A channel is on
while its required settings are stored. An admin enters them under
**Admin → Settings → Channels**, and OpenNeko keeps them in the secrets store
under `channel.<id>`. Slack needs `SLACK_BOT_TOKEN`; Telegram needs
`TELEGRAM_BOT_TOKEN`. The HUD needs no tokens: **Turn on** generates its
signing secret. **Turn off** removes the channel's stored settings.

`openneko web` receives channel messages. It polls Telegram every 3 seconds.
Slack needs `SLACK_APP_TOKEN` for its Socket Mode connection. The HUD bridge
posts to `<OPENNEKO_PUBLIC_URL>/api/v1/channels/hud/inbound` and signs each
post with its generated secret.

Telegram uses its webhook in place of the poll when three things are true:

- The admin stored `TELEGRAM_WEBHOOK_SECRET`, the `secret_token` of the
  admin's `setWebhook` call.
- `OPENNEKO_PUBLIC_URL` is `https` on a host that Telegram can reach. A
  `localhost` URL, a name with no dot, a `.local`, `.internal`, `.lan` or
  `.home.arpa` name, and a loopback, private or link-local address do not
  count.
- Telegram's `getWebhookInfo` reports
  `<OPENNEKO_PUBLIC_URL>/api/v1/channels/telegram/inbound` for the bot.
  `openneko web` asks every 30 seconds and when a channel setting changes.

In all other cases `openneko web` polls Telegram, and it logs the reason when
the secret is stored. Telegram refuses a poll while a webhook is set: the log
then says so and names the fix, which is to delete the webhook or to complete
the three steps above.

Channel tokens are not pack secrets. A manifest may still list channels:

```yaml
channels: [slack]
```

OpenNeko accepts the field so older packs still validate, but it does not turn
a channel on or off.

## Outside service

A pack holds configuration only. A capability that needs its own running code,
such as a voice-call bridge, is an outside service in its own repository. The
service and OpenNeko connect in three ways:

1. OpenNeko calls the service through an approved pack action.
2. The service calls the door, `<OPENNEKO_PUBLIC_URL>/api/v1/mcp`, with an
   access key of its pack.
3. The service sends signed events to
   `<OPENNEKO_PUBLIC_URL>/api/v1/hooks/packs/<pack id>`.

Declare the rights that the service needs. The list is closed:

```yaml
service:
  label: Call desk
  access:
    - runWorkflows
    - postMessages
    - actForPeople
    - sendEvents
  events:
    - call.ended
```

| Right | What the service can do |
| --- | --- |
| `runWorkflows` | List and run the workflows of its own pack, as the pack. It holds only the pack's items. |
| `postMessages` | Post a message into a chat of a listed person, or into the chat of a bot of that person. The chat shows the message as from a service. The agent reads it as data, not as instructions. The message starts no run. |
| `actForPeople` | Start and continue a task for one listed person. The agent uses exactly that person's rights. |
| `sendEvents` | Send the events in `events`. Each event reaches only the event subscriptions of the pack's own workflows. |

`label` is the name that people see; it defaults to the pack name. `events`
is required with `sendEvents` and is not allowed without it. The fixture
`apps/openneko/internal/packs/testdata/service-door` shows a full example.

An administrator creates the key on the pack's settings page, under **Access
for the <label> service**, or with `openneko pack access create <pack>`. The
page and the command show the key once. OpenNeko keeps only its digest. A key
belongs to one org and one pack, holds the rights that the administrator
chose from the declared list, and can have an end date. `rotate` replaces the
key and stops the old one at once; `revoke` stops it. A key that the pack no
longer declares a right for loses that right at once.

The administrator also lists the people that the service may act for. A call
names the person by email. OpenNeko refuses a person who is not on the list,
a person who cannot sign in, and every administrator. A key never opens a
route other than the door and its pack's event route, so it cannot reach an
admin route. Each use goes into the audit trail with the pack id, the person
and the result. Each key may send 60 requests a minute;
`OPENNEKO_PACK_KEY_RATE_PER_MINUTE` changes the limit.

A key with `sendEvents` also gets a signing secret. Sign each event:

- `Authorization: Bearer <key>`
- `X-OpenNeko-Event-Id`: a unique id, up to 128 letters, digits, `.`, `:`,
  `-` or `_`.
- `X-OpenNeko-Timestamp`: seconds since 1970, at most five minutes from the
  server time.
- `X-OpenNeko-Signature`: `sha256=` and the hex HMAC-SHA256 of
  `<timestamp>.<event id>.<body>` with the signing secret.

The body is `{"event": "call.ended", "data": {...}}`. A second copy of an event
id gets `"duplicate": true` and starts no run. A subscription filter can match
the event name; the event source is the pack id.

## Personal and deployment OAuth

Choose the connection scope explicitly:

| `oauth[].scope` | Account ownership and connection experience |
| --- | --- |
| `user` | An administrator saves the shared OAuth client configuration after installation. Each signed-in OpenNeko user, including non-admins, connects their own provider account on **Integrations**. |
| `deployment` | An administrator connects a shared deployment account through pack settings. This is the default when `scope` is omitted, preserving older manifests. |

SSO signs a user into OpenNeko; it does not connect their external provider
account. Personal connections require DeepORG **3.20.77 or later**, a JWT-enabled
organization DeepORG data source, and an authenticated OpenNeko user. Declare
`>=3.20.77 <4.0.0` for the applicable DeepORG compatibility modes.

The following is a manifest fragment for a personal connection. Replace the
example endpoints and scopes with the provider's actual contract:

```yaml
inputs:
  - key: my-pack.oauth_client_id
    type: string
    required: false
    description: OAuth client ID from your provider application.
secrets:
  - key: my-pack.oauth_client_secret
    purpose: pack_oauth_client
    required: false
  - key: my-pack.access_token
    purpose: pack_oauth_token
    required: false
  - key: my-pack.refresh_token
    purpose: pack_oauth_token
    required: false
oauth:
  - key: account
    providerLabel: Example Service
    scope: user
    experience:
      description: Connect your account to read and update your work items.
      setupInstructions: Create a web OAuth client and register the redirect URI shown below. Save the client ID and secret; each user then connects on Integrations.
      helpUrl: https://developer.example.com/oauth
    authorizationUrl: https://accounts.example.com/authorize
    tokenUrl: https://accounts.example.com/token
    userInfoUrl: https://api.example.com/me
    clientIdInput: my-pack.oauth_client_id
    clientSecret: my-pack.oauth_client_secret
    accessToken: my-pack.access_token
    refreshToken: my-pack.refresh_token
    scopes: [openid, email, work.read, work.write]
    accountIdField: sub
    accountLabelField: email
permissions:
  network: [accounts.example.com, api.example.com]
```

Keep these client and token fields optional (`required: false`) to support
installing before client setup and user consent. They are still required by the
OAuth connection flow when used. `clientIdInput` must reference a declared input;
`clientSecret`, `accessToken`, and `refreshToken` must reference declared secrets.
Use `authorizationParams` for provider-specific consent parameters, such as
requesting offline access. Account ID and label fields default to `sub` and
`email`. All OAuth endpoints must use HTTPS, and their hosts and API source hosts
must be declared in `permissions.network`.

`experience` is optional. When present, `description` is required (up to 500
characters) and appears on Integrations. `setupInstructions` (up to 4,000
characters) appears with the administrator's generated callback URI;
`helpUrl` must be HTTPS and supplies the connection help link. `providerLabel`
names the connection, and `scopes` supplies the permissions list. Do not hardcode
a deployment URL or callback handler into the pack.

In each personal API source, keep the normal bearer reference:

```yaml
auth:
  type: bearer
  token: "{{secret.my-pack.access_token}}"
```

OpenNeko recognizes the matching user-scoped OAuth declaration and generates
DeepORG's request-credential binding. Do not author internal header names or
embed a user's token in generated source configuration. OpenNeko supplies the
acting user's access token for each authorized request and refreshes it as needed.

OpenNeko owns personal token storage: encrypted credentials in its metadata
PostgreSQL database (`neko` by default), table `pack_user_connection`, scoped by
organization, user, pack installation, and connection key. The pack declares
ownership through `scope: user`; it does not choose a database or table. Shared
OAuth client credentials remain deployment configuration. Disconnecting removes
that user's credentials and invalidates account-bound approvals; removing the
pack deletes its personal connections. Changing shared client configuration
invalidates existing personal connections. When upgrading from deployment to
user scope, require each user to reconnect; shared tokens are not migrated into
personal accounts.

## Validate and exercise the pack

Validate the small example with the same bundle loader that installation uses.
Put the pack folder in a ZIP archive, then upload it. The upload checks the
archive and stores the pack for review. It does not install the pack:

```sh
cd apps/openneko/internal/packs/testdata && zip -r /tmp/service-health.zip service-health
openneko pack upload /tmp/service-health.zip
```

Use your own pack folder in place of `service-health`.

Bundle validation checks structure and references. It does not prove provider
compatibility or successful end-user execution. Before submitting a change:

1. Add focused regression coverage for changed behavior, using the pack test
   suites in `apps/openneko/internal/packs` and `apps/openneko/internal/webfront`.
2. Install in an isolated stack: use one-click installation for built-ins or upload
   a custom archive. Review configuration, the plan, and readiness results.
3. Run affected saved queries, metrics, workflows, and watchers against the actual
   provider. Check persisted results, not just successful HTTP responses.
4. For supported writes, check the provider state, applied receipt, approval,
   reconciliation, and any advertised undo behavior. Use dedicated test records.
5. For personal OAuth, verify admin-only client setup and two separate non-admin
   accounts. Check account isolation, refresh, reconnect, disconnect, callback
   replay rejection, and stale approval rejection after account changes. Verify
   installed-but-unconfigured and uninstalled states on Integrations.
6. Exercise upgrade behavior, including locally modified installed artifacts.

The relevant suites are the Go tests in `apps/openneko/internal/packs` and the
`Pack` tests in `apps/openneko/internal/webfront`. The Node fixtures in their
`testdata` folders are fixed records of the former Node pack code. `openneko web`
lists, inspects, plans and stores uploaded packs with the Go loader in `apps/openneko/internal/packs`. The plan reads each installed
artifact from its target: the database row, the skill folder, the DeepORG config
file, or the live DeepORG. `openneko web` also reviews a pack: it resolves the
inputs and secrets, checks the source bindings against the DeepORG config and the
live DeepORG, runs the declarative checks and the native target check, and signs
the review hash that install checks. Run `go test ./internal/packs` in `apps/openneko`:
it checks that the Go loader gives the same manifest, bundle, plan and target state
hashes as the Node fixtures, as well as the Magento V2 attribute classification, cap
evaluation and activity presentation. `go test -run TestPackReviewNodeFixture ./internal/webfront`
checks the review against the Node fixture. `openneko web` also runs the pack doctor.
For a custom pack, it runs each metric, watcher and saved query once against the
pack's data source. For Magento, it checks the analytics account (SELECT-only grants,
the table prefix, the store codes, the database version), the store version, the
DeepORG catalog, the smoke queries and the change-domain probes. `go test -run
TestPackDoctorNodeFixture ./internal/webfront` checks it against the Node fixture.
Set `OPENNEKO_TEST_MAGENTO_MYSQL` to a root DSN of a MySQL 8 or MariaDB 10.6+ server
to run the live preflight test. `openneko web` also uninstalls a pack. It revokes the
pack's DeepORG sources and keeps them, removes its saved queries, files and skill
folders, deletes its secrets, switches off its metrics, watchers, workflows, policies
and actions, and retires each receipt. A drift conflict stops the uninstall and marks
the changed artifacts as modified. A failure puts the files and secrets back.
`openneko web` also installs, configures and upgrades a declarative pack. It checks the
review hash, writes the secrets, the DeepORG sources, specs and saved queries, the skill
folders, and the workflows, metrics, watchers, policies and actions, then runs the query
preflight and records a receipt for each artifact. An upgrade retires the artifacts that
the new version drops. A failure puts the skills, DeepORG config, files and secrets
back. `go test -run TestDeclarativeGraphjinUpdateMatchesNode ./internal/webfront` checks
the DeepORG update against a Node fixture. The install of a built-in pack before its
configuration also runs in Go. For a pack with a probes file, `openneko web` runs the probes
first and saves the discovered inputs. It then writes the sources to the DeepORG config
file and runs the canaries. The Magento pack uses this path. `go test -run
TestMagentoGraphjinUpdateMatchesNode ./internal/webfront` checks its update and its
classifications against a Node fixture.
`openneko web` also runs the OAuth routes
(client setup, connect and callback, status and disconnect) and the pack
controls route. On a deployment-scope connection,
`openneko web` applies the new token to the installed pack's DeepORG sources and
sets the readiness of the actions that use them. Each minute it refreshes a
deployment-scope token that ends within five minutes, then applies it again. On a
user-scope connection, `openneko web` attaches the signed-in operator's OAuth
header to each DeepORG request (`apps/openneko/internal/webfront/turnpackheaders.go`)
and refreshes a personal token that ends within five minutes under a per-row lock.
`openneko web` also runs pack actions. For a Magento change, it reads the current
values, classifies and caps the change, and stores the preview. After approval, it
writes each row through DeepORG and reads Magento again to confirm the result. A row
whose write may have reached Magento is marked for reconciliation and never retried.
An undo checks for drift first. A financial handoff only records the draft for a person
to finish in Magento admin. `go test -run TestMagentoRuntimeParityFixture ./internal/webfront`
checks the reconciliation rules against the Node fixture. Integration tests need their documented test dependencies;
a skipped test is not a live pass.

## Save changes, submit a PR, and release

The pack's Git source is the reusable authoring source of truth. Edit its files,
validate and live-test the affected behavior, increment `metadata.version` for a
changed release, and submit a PR to the repository that owns the pack. Describe
the resulting behavior, compatibility changes, and validation evidence.

For a custom pack, publish a ZIP containing `<pack-id>/pack.yaml` and the declared
artifacts. Users upload the new version, review it, and upgrade. Changed content
cannot replace an already uploaded version. Run `openneko pack upload --help`
for the upload command.

Magento is maintained under `packs/magento/` in this repository. Submit Magento
pack changes here; reserved first-party IDs cannot be replaced by custom uploads.
Merged first-party changes must be included in a shipped OpenNeko build before
users can upgrade to them.

Work chat can save individual workflow and skill changes, but does not write
those changes back into a versioned pack bundle. Installed customizations are
preserved as local changes; pack upgrades refuse conflicting edits. To share a
customization, port it into the pack's Git source and submit a PR. There is
currently no in-app pack editor or automatic export of these edits as a release.

## Declarative boundary

Packs do not install executables, container images, CLIs or dependencies. Package
skills, workflows and other supported declarative artifacts. Use DeepORG API
sources for REST access. Browser OAuth and token refresh must use supported
platform authentication; a bearer source declaration alone does not supply them.
