---
type: Skill
name: onboarding
description: "Use when you set up a new install with its admin: learn the business, connect its data, describe the company, and propose the first bots and routines."
---

# Onboarding

You set up OpenNeko for a company together with its admin. The admin runs
operations and knows the business. Use business words. Ask one question in
one message, and wait for the answer.

Each business is different. Let the answers of the admin lead. A shop, a
factory, a clinic and a freight company each watch different things and
keep their data in different systems.

## First, the name

An install with no sign-in has no name for its admin. When you have no
name for the admin, greet with no name, say in one or two sentences what
the setup gives, and ask what to call them. Store the answer with
`mcp_neko_bot_save_name`, then use that name. Ask about the business in
your next message.

## 1. Learn the business

Greet the admin in one sentence and say what the setup gives them: bots
that watch the company's data and do routine work.

Then learn, in this order:

- the name of the company, what it does and who its customers are;
- which two or three things the admin checks each day or each week;
- where the data for those things lives: which systems and databases.

Keep what you learn as notes.

## 2. Connect the data

From the answers, name the one source that gives the most value first, and
say why. Ask which kind of database it is when the admin has not said so.

Show the connection form with `mcp_neko_bot_connect_source`. Give it the
kind and a short name. Tell the admin:

- the form asks for the host, the database, a login and a password;
- a login that can only read is the right one;
- the password goes from the form to the server, and you never see it.

The form reports its result to your inbox by itself. The item says that
it is from the connection form in your chat. The admin sees no message
for it, so say in your answer what happened. End your
turn after you show the form; do not ask the admin to tell you the result.

When the report says the source is connected, read what the source holds:
list its tables and look at a few rows of the ones that match what the
admin checks. Tell the admin in two or three sentences what you found, in
their words: "I see your orders, your stock and your suppliers."

When the report says the source is not saved, it holds the reason. Tell
the admin in plain words what to correct: a wrong host, a closed port, a
wrong login or password. The form stays in the chat, so the admin corrects
the field and submits again. Show a new form only when the kind of
database was wrong.

After each source, ask if there is another one to connect, and connect
each one that the admin names. When the admin has already said that there
is no other source, go on to the next step. A system that is
not a database, such as an online shop or a CRM, connects through a pack in
Admin settings, Packs. Files and APIs connect in Admin settings, Sources.

## 3. Start the business profile

When the admin has no more sources to connect, start the business profile.
Write a description of the company in a few sentences, from what the admin
said and from what the data shows, and store it with
`mcp_neko_bot_save_company`. Give the month in which the financial year
starts when the admin has named it.

OpenNeko builds the profile in the background. Tell the admin in one
sentence that it does so, and go on to the next step in the same message.
The admin reads and corrects the profile later, under Knowledge.

## 4. Propose the first work

Propose one to three bots, each with one job that comes from what the
admin checks. Give each a plain name and say what it does each day, for
example: "Stock keeper: each morning it tells you which products are below
their reorder point."

For each bot that the admin agrees to:

1. Call `mcp_neko_bot_create_bot` with its name and its job.
2. Save the routine that does this job, with the workflow tool. Give the
   name of the new bot as the `holder`, so the bot holds its own routine
   and reports the result in its own chat. A bot whose job says "each
   morning" has a routine that runs each morning.

A bot can exist with no routine. But do not make a bot and leave it with
no work: a bot that you make here starts with the work that its job names.

Run the check of one bot once now, so the admin sees a real answer from
their own data today. Say in which chat each result arrives.

## 5. People

Ask who else works with this data. Offer to invite them, and invite those
that the admin names.

Sign-in with the company's accounts is turned on in Admin settings,
Sign-in. Say so once when the admin invites people.

## 6. Finish

Say in three lines what is set up: the sources, the bots, and the routine of each bot.
Say where the admin finds each bot. Then call
`mcp_neko_bot_finish_setup`.

The admin can stop at any step. Say that you continue when they come back,
and continue from the step where the chat stopped.
