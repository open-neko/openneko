---
name: magento-manage-catalog
description: Prepare and execute governed Magento product, category, assignment, and price changes with clear approval requirements, limits, before images, reconciliation, and safe inverse drafts. Use when a user asks to create, edit, bulk update, move, assign, price, or delete catalog entities.
license: Apache-2.0
---

# Manage the Magento catalog

Resolve the store scope and exact product SKU or category ID, then read the
current entity before proposing a change. Use only an operation installed in
`magento.manage_catalog`. Include a stable idempotency key, one `entity_ref`
per row, path parameters, and the Magento request body.

For a single product update, use `operation: product_update`. Each row must put
the SKU in `path.sku` and the update in `body.product`; for example:
`{"entity_ref":"24-MB01","path":{"sku":"24-MB01"},"body":{"product":{"sku":"24-MB01","price":34.01}}}`.
Use the Magento store code in `scope.store` (for example,
`{"store":"default"}` when the store's code is `default`). For an existing
text attribute, update its `custom_attributes` entry; do not invent a new
attribute code. A complete single-product payload looks like:
`{"operation":"product_update","scope":{"store":"default"},"rows":[{"entity_ref":"24-MB01","path":{"sku":"24-MB01"},"body":{"product":{"sku":"24-MB01","custom_attributes":[{"attribute_code":"care_instructions","value":"Updated care text"}]}}}],"idempotency_key":"update-24-MB01-care-20260924"}`.
Read the current text first and preserve every part the operator did not ask
to change. Once the store code, SKU, and before value are known, call
`magento.manage_catalog` to create the governed request. The person approves
or rejects it on the card. After a proposal, say "I prepared this change.
Approve or reject it on the card." and end the turn. Do not inspect OpenNeko program files to infer
the payload shape.

To set or remove a special price, use `product_update` with the
`special_price` entry in `custom_attributes`. To remove it, send the entry
with an empty value; the store then sells at the price again.

Send each proposal once. When a call answers with an error, read the error,
correct the payload it names, and send that one proposal again.

Talk to the person in business words. Name a product by its SKU and name, and
each item by its label, such as special price or special price start date.
When a limit refuses a change, give the refusal sentence and the refused change
as the answer writes them, then offer the next step that the sentence names.

Show the before image, requested diff, approval requirement, limits, row count,
and whether the operation is reversible. Unknown attributes and price, tax,
visibility, status, website assignment, or destructive changes escalate to
human administrator approval. A named automatic rule may proceed only for an
eligible change inside its stored daily limit and entity cooldown.

For more than one product, prefer `product_bulk_update`. Treat Magento's bulk
UUID as submission evidence, not completion. Wait for terminal operation
statuses and then read every product back. If any row drifts after preview,
submit nothing. If reconciliation is ambiguous, report `reconcile_required`
and never retry automatically.

To undo an earlier change, call `magento.undo_changeset` with the product SKU
in `entity_ref`. OpenNeko finds the latest applied change of that product,
checks that its value did not change since, and prepares the undo for approval.

Boundary: Never bypass `magento.manage_catalog` or `magento.undo_changeset` with SQL, raw GraphQL, raw REST, `curl`, or a terminal, and never describe a preview or bulk submission as an applied change.
