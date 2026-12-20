---
name: pack-authoring
description: Write or change an OpenNeko solution pack by hand, from the pack format in PACKS.md, and run the repository's pack check on it. Use whenever someone wants to connect a system or an API to OpenNeko, write or change a pack, add an action, a change set, an undo, a handoff, a probe, a gate, a management page or activity words, or fix a pack check error, even if they do not say "pack".
---

# Pack authoring

A solution pack connects one business system to OpenNeko. It is a folder of
YAML, JSON, GraphQL and Markdown files. This skill tells you how to write one
by hand, check it, and install it. The full format is in `PACKS.md` at the root
of the repository. Read the section that each step names before you write
that part.

## Why the rules are strict

Keep these three facts in mind. They explain most of the rules.

1. **A pack is untrusted configuration.** Core runs no code from a pack. It
   checks every file at upload and again at install, and it refuses any field
   that it does not know. Never invent a field. When you need a field, find it
   in `PACKS.md` or in `apps/openneko/internal/packs/` (`manifest.go`,
   `artifacts.go`, `controls.go`, `probes.go`, `page.go`, `bodychecks.go`).
2. **Core applies the safety rules.** Approval, caps, the read before and after
   a write, undo, body checks, address checks: core does them for every pack.
   The pack declares what to change and the words to show. It cannot turn a
   core rule off. Do not write a pack that tries to work around a rule. See
   "Safety rules that core always applies" in `PACKS.md`.
3. **An operations person reads every label.** Action labels, record labels,
   descriptions, probe messages, page text and activity words appear on
   approval cards and admin pages. Write them in business words: "Change day
   rates", "1 day rate", "The booking system refused the API token". Do not
   show field names, operation ids or HTTP jargon to that person.

When a capability needs its own running code, do not put it in a pack. It is
an outside service in its own repository. See "Outside service" in `PACKS.md`.

## Workflow

Work in small steps. Run the pack check after each step and fix every error
before you go on.

### 1. Ask what system and what work

Find out:

- Which system, and how OpenNeko reaches it: a REST API (base address, auth
  type) or a database (engine, read-only login).
- What people want to read, and what they want the agent to change.
- Which changes are routine, which need a person, and which a person must
  always finish in the system (money out, refunds, account access).
- Which words the business uses for its records: "booking", "day rate",
  "ticket". Use these words in every label.

When the user gives an API, read its real documentation or spec. Describe only
the operations that the pack uses. Do not guess paths or fields; ask.

### 2. Start read-only

Copy `references/my-pack/` to a new folder. Rename the folder, `metadata.id`,
the input and secret keys, the source name and the skill. The folder name must
equal `metadata.id`.

Write:

- `pack.yaml`: see "The manifest" and "Inputs and secrets".
- `graphjin/sources.yaml`: one API source, or a database source with an
  `allowlist`. See "Sources".
- `graphjin/specs/<name>.yaml`: an OpenAPI spec of the reads. Every `$ref` is
  local. See "Specs, relationships and saved queries".
- A skill that tells the agent what to read and how to name records.

Check it. A read-only pack is a useful pack. Install it and try it before you
add writes.

### 3. Add actions with approval

For one write, add a `graphjin_api_operation` action and a policy with
`mode: ask`. See "Actions and policies".

- Give the action a `kind` that starts with the pack id and uses `_` between
  words, such as `ticket_desk.close_ticket`.
- Add `label`: a short verb phrase in business words. Only API actions take
  `label`. Change set, undo and handoff actions refuse it; their cards use
  `recordLabel` and the activity words.
- Add the write operation to the spec. A GET cannot be a write.
- Add `api.write: true` to the source's `capabilities` and set
  `read_only: false`.
- Add `bodyChecks` when the body holds text, HTML, links or files. They only
  add to the core checks.
- Add `lockedBody` for a field that the agent must not choose, such as a
  sender. Add `idempotencyHeader` when the API supports one.

### 4. Add change sets with undo

Use a change set when the agent changes records that people care about and
that can be read back: prices, rates, stock, statuses. See "Change sets",
"Controls, caps and automatic rules" and "Handoffs". Start from
`references/bike-rentals/actions/change_day_rates.yaml`.

A change set needs all of these:

- An API source with `bearer` auth or an `api_key` in a header, and an `executor` with `root_prefix` and
  roles. Each `mutationRoot` starts with `root_prefix`.
- For each operation: `readPath`, `defaultClass`, `entityType`, `reversible`,
  `recordLabel`, an `entityIdField` that people know, `inverseOperation`,
  `units` for each changed number, and `confirm` rules.
- A `changeset_undo` action, and a policy that covers both actions.
- A controls file with a domain, the reviewed fields in `classifications`,
  caps, `capRules` and, for automatic changes, `autoRules.dailyCap`.
- A probes file with a gate whose `name` equals `readiness.capability` of the
  action, on the same source, with a part for `readiness.domain`.
- A `handoff` action for work that a person must finish, such as a refund.
  Give `recordLabels` so that the card names the record, such as "order 77".

### 5. Add probes, the page and activity words

- A probe for each thing that can stop the pack: the address, the token, the
  read-only login. Write each message as what is wrong and what to do. See
  "Probes, gates and canaries".
- A management page with `domainControls`, a `notice` for what OpenNeko will
  not do, `activity` and `checks`. See "The management page".
- The `activity` section of the controls file. See "Activity words".

### 6. Check, install and try

Run the check (see below). Then install on a local OpenNeko:

```sh
zip -r <pack-id>.zip <pack-id>
openneko pack upload <pack-id>.zip
openneko secrets set pack.<pack-id> <SECRET_KEY_IN_CAPITALS>
openneko pack install <pack-id> --input <key>=<value>
```

Turn on the policy, ask the agent for a real change in a chat, and read the
approval card. Check the record name, the old and new values with their unit,
and the label. Approve it and check the system. Undo it and check again. The
pack check does not prove that the system accepts the calls; only this test
does.

## The pack check

From the repository root:

```sh
skills/pack-authoring/scripts/check-pack.sh path/to/<pack-id> '{"<input.key>":"<value>"}'
```

Give a value for each required input that has no default. The script runs the
upload check and the review check with no server and prints
`PACK CHECK PASSED` or `PACK CHECK FAILED (<stage>): <error>`. It needs Go.

Without a checkout, `openneko pack upload` runs the upload check and
`openneko pack review <pack-id> --input …` runs the review check.

To fix an error, find it in the "Troubleshooting" table at the end of
`PACKS.md`. Fix the cause, not the symptom: do not delete a required part to
make the check pass.

## Pitfalls

These mistakes pass a quick read and fail in use.

- **Action kind and tool name.** The agent sees each action as a tool whose
  name holds only lowercase letters, digits and `_`, at most 42 characters.
  Core changes other signs to `_` and adds a hash to a long name. Keep the
  kind short, such as `ticket_desk.close_ticket`. Never use a core kind such
  as `send_webhook`.
- **Record labels that core can read back.** Core never shows the agent's
  `entity_ref` on the card. It names the record from the lookup keys, the
  `entityIdField` of the record that it read, the `identity` path value, or
  the `readPath` values. Set `entityIdField` to a field that the read reply
  holds and that people know, such as a code or a number. Set `recordLabel`
  to a business noun, such as `day rate`; the card shows "1 day rate" when
  it finds no name.
- **Money units and the currency.** Give each changed number a `units` entry.
  A money field needs `currencyInput` (a declared input, which a probe can
  discover) or `currencyField` (a field of the record that core reads). The
  currency is a three-letter code. Without one, the card shows a plain number.
  A percent field with a new value of 90 or more stops the change.
  An operation with a money unit must list `bodyFields`, the only fields its
  body may hold. Name the inner fields of an object or a list of objects with
  a dot (`tier_prices.qty`), or put the field in `noMoney` when no amount can
  travel in it. A field in `units` cannot be in `noMoney`. The install
  review lists both kinds of field, so check them there. Money inside a keyed list, such as a store attribute list,
  needs `in: [{list, key, codes}]` on the field that holds the amount. Add
  `labels` (code to words) so that the approval card names each item, such as
  "special price". Add `none` (code to words), such as
  `{special_to_date: no end date}`, for the words of an item that the record
  does not hold. Add `clear: "null"` or `clear: empty`, the form that removes
  an item's value, so that an undo can remove an item that a change added.
  Use `empty` for a text field and `"null"` (in quotes) for a number field,
  because a store can keep an empty text in a number field as a zero. Add
  `baselines` (code to field), such as `{special_price: price}`, when a new
  item replaces another money field. The limits then count only the
  difference, not the whole new value, also when a change removes the item.
  Add `with` (code to codes), such as
  `{special_price: [special_from_date, special_to_date]}`, when the system
  sets other items by itself with the item. An undo then clears them too.
  A change to one of these items, while the record holds the item, counts
  as the move from the baseline to the stored value of the item.
- **Dates.** Give each date field `{ unit: date }`, and each date item of a
  keyed list a `units` entry under its code, such as
  `special_to_date: { unit: date }`. The card then writes "20 January 2027",
  and the check after a write accepts the `2027-01-20 00:00:00` that a store
  reads back for `2027-01-20`.
- **A private address typed by the admin.** Core reaches a private or
  loopback address only when one input gives the whole scheme and host of
  `base_url`, the input has no default, no values and no discovery, no probe
  sets it, and the admin saved a value. Do not give such an input a default
  such as `http://localhost`. Templates fill the whole value:
  `"{{x.base_url}}/v1"` fails, so put the full address in the input.
- **`label` belongs to API actions only.** A `label` on a change set, undo or
  handoff action fails the check with `unrecognized key(s): label`.
- **Body checks only add.** `bodyChecks` adds checks to the core checks. It
  cannot turn one off, and a check name that core does not know fails.
- **Change set auth.** A change set source must use `bearer` auth or an
  `api_key` with `key_in: header`. The check refuses any other sign-in.
- **A gate for each change set.** Without a gate that matches
  `readiness.capability`, the action installs blocked.
- **Unreviewed fields.** A field that `classifications` does not list needs a
  person, also in a class-2 domain.
- **Empty folders.** Each folder that the manifest names must exist. Leave out
  a folder and its entry when the pack has no such files.
- **YAML flow maps.** Write `http:` with `path:` in block style. A `?` inside
  `{ path: /a?b=1 }` breaks the parser.
- **Stable names.** Keep `key`, `targetRef`, file names and skill folder
  names stable across versions. Raise `metadata.version` for each change.

## Before you finish

Check each item:

- The pack check passes.
- Each field is in `PACKS.md` or in the loader code. No field is invented.
- Every label, description, message and page text uses business words.
- Each input and secret has a `label` and, where it helps, a `description`.
  The pack check warns about a field with no label.
- Each change set has `recordLabel`, `entityIdField`, `units`, `confirm`,
  `inverseOperation`, an undo action, a controls file and a gate.
- No credential value is in any file. Credentials are `{{secret.<key>}}`.
- Writes have a policy with `mode: ask` unless the user chose otherwise.

## Files

- `references/my-pack/`: a minimal read-only pack. Copy it to start.
- `references/bike-rentals/`: a complete small pack for an invented bike
  rental shop: an API source, a booking note action, a day-rate change set
  with undo, a refund handoff, controls, probes and a page. It is the worked
  example of `PACKS.md`.
- `scripts/check-pack.sh`: the pack check with no server.
- `scripts/packcheck_test.go`: the test that the script lays over the
  `webfront` package.
