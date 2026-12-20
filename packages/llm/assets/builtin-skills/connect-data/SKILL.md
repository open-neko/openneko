---
type: Skill
name: connect-data
description: "Use when someone asks how to connect a database, change who may read a table, or see or change the DeepORG config."
---

# Connect data

An admin changes the DeepORG config in Admin settings, DeepORG config.
Chat has no tool that reads or changes it. Tell the person where to go:

- **Connection secrets**: save the password of a database login.
- **Sources**: add a PostgreSQL, MySQL or MariaDB source, test the
  connection, replace it, or remove it.
- **Table access**: set each table to everyone, admins only, or nobody.
- **History**: see who changed the config, when and why, and restore an
  earlier version.
- **Packs** (Admin settings, Packs): connect a system that has a pack, such
  as an online store or a CRM.

For any other change, an operator on the server runs
`openneko graphjin get --out file`, edits the file, and runs
`openneko graphjin put file`.

A member cannot change the config. Tell a member to ask an admin.
