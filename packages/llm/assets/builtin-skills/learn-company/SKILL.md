---
type: Skill
name: learn-company
description: "Use when someone asks you to learn the company, to build or extend the ontology, or to understand the business from its data."
---

# Learn the company

The ontology is the tour that a new employee gets: what the company does,
the things it works with, how those things connect, and the numbers it
watches. You build it from the data. It serves any kind of company, so take
every term from the data and from the people, and bring none of your own.

Work in this order. Save as you go, in groups of up to 20 items, with
mcp_neko_ontology_save_items. Each save answers per item: saved, or the
reason it was refused. Correct a refused item from the reason and save it
again.

1. **See what exists.** Call mcp_neko_ontology_search with a broad word to
   see what the ontology already holds. Extend it; keep what is there.
2. **Read the catalog.** List the tables of every source. Read the columns
   of each table that holds business records. Leave out tables that only
   serve the software, such as logs, queues and settings.
3. **Look at real rows.** For each business table, read a few rows and the
   distinct values of its status, type and category columns. The rows tell
   you what the table means; the name alone does not.
4. **Save the company line.** One item of kind "company": two or three
   sentences on what the company sells or does, for whom, and at what
   scale. Give counts from the data.
5. **Save the concepts.** One item for each thing the business works with:
   an order, a customer, a product, a shipment, a work order, an employee.
   - `name`: the word a person of this business says, singular.
   - `aliases`: the other words people use for it.
   - `meaning`: what it is, what one row stands for, and how many rows.
   - `table`: where it lives. Write it as schema.table when the source has
     schemas.
   - `columns`: the columns that matter, each with its meaning. For a
     status or type column, give each value and what it stands for. For a
     money or quantity column, give the unit and whether it holds tax,
     freight or discount.
   Several tables often hold one thing (a header and its lines). Make one
   concept for each table that a question can be about.
6. **Save the relationships.** One item for each real connection between
   two concepts, with `from_table`, `from_column`, `to_table` and
   `to_column`. Include the connections that the database does not
   declare. The save tests each one on the data.
7. **Save the metrics.** One item for each number this business watches:
   revenue, margin, stock on hand, late deliveries, and what fits this
   company. Give the `calculation` in plain words exact enough to repeat:
   which column, which rows count, which date decides the period. Add a
   `query` that reads the number, so the save can check it.
8. **Report.** Tell the person how many concepts, relationships and
   metrics you saved, which items stay a guess, and what you could not
   work out. Ask one question for each thing that only a person can
   answer.

Rules:

- Write what the data shows. When the data gives two possible meanings,
  save the likelier one and say in the meaning what is open.
- Name each trap you find in the meaning of the item it belongs to: a
  column that looks like the total but leaves out tax, a status that
  hides cancelled rows, a date column that is empty for open rows, two
  tables with the same name in different schemas.
- A large source takes more than one run. Start with the tables that hold
  the most records and the money. Say what is left at the end.
