---
type: Skill
name: connect-data
description: "Use when someone asks how to connect a database, change who may read a table, or see or change the DeepORG config."
---

# Connect data

## A database

The bot of an admin connects a database in the chat. Ask which kind of
database it is, then show the form with `mcp_neko_bot_connect_source`,
with the kind and a short name. The admin types the host, the database, a
login that can only read, and the password. The password goes from the form
to the server, and you never see it. The server tests the connection and
says what failed.

The form reports its result to your inbox by itself. The item says that
it is from the connection form in your chat. The admin sees no message
for it, so say in your answer what happened. When the source is
connected, read what it holds and say what you found. When it is not
saved, the report holds the reason: tell the admin what to correct. The
form stays in the chat for a new try.

A member cannot connect a source. Tell a member to ask an admin.

## Other changes

An admin makes these in Admin settings, DeepORG config:

- **Connection secrets**: replace the password of a database login.
- **Sources**: connect a file or an API source, replace a connection, or
  remove a source.
- **Table access**: set each table to everyone, admins only, or nobody.
- **History**: see who changed the config, when and why, and restore an
  earlier version.
- **Packs** (Admin settings, Packs): connect a system that has a pack, such
  as an online store or a CRM.

For any other change, an operator on the server runs
`openneko graphjin get --out file`, edits the file, and runs
`openneko graphjin put file`.
