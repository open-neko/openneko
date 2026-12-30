# OpenNeko Features

OpenNeko is an AI teammate for your business data: ask questions in plain
language, get trustworthy answers, and let it watch things for you — safely,
with every action approved and audited. This page describes everything that
has shipped, in plain language, organized by what it does for you. Each
feature links the pull request(s) that shipped it; the [complete PR
index](#complete-pr-index) at the bottom covers every PR in one table.
The [documentation](https://openneko.app/docs/) tells you how to use each feature.

---

## Your own bots

The web app opens on chat. Each person makes their own bots and talks to them
the way they would text a colleague. Admins reach the full console from the
profile menu.

| Feature | What it does for you | Shipped in |
|---|---|---|
| Bots you make yourself | Pick a name, a coat and a pattern on the New bot screen. Each bot gets a neko avatar and can use everything you can access. | #449 |
| One running chat per bot | A bot keeps one conversation. Desktop shows your bots in a sidebar beside the open chat. Long chats open at the latest message and load older turns as you scroll up. | #449 |
| Instructions the bot keeps current | The bot writes its own instructions from what you tell it and tunes them as you talk. | #449 |
| Talk to a chat | Tap the microphone in any chat and speak English or Arabic. The words appear in the message box, and OpenNeko sends them when you stop talking. A person can turn that off and send by hand. The browser turns speech into text on the device, so no recording leaves it. The first use downloads a voice pack of about 35 MB from Hugging Face. Each person sets their language on their own page. | Voice |
| Routines in the chat | Tell a bot when to act: on a schedule, on an event, or when a value changes. A routine is a workflow that the bot holds. Its run works in the background, the result goes to the bot's inbox, and the bot tells you in its chat. You choose whether the bot hears of each result or only of one that needs you. A bot holds 20 routines at most. | #449, #593 |
| A message to a busy bot waits | Write while the bot works. The server keeps your message, and the bot answers all the waiting messages in one turn when its run ends. A group chat takes one message at a time. | #593 |
| Skills found by meaning | The bot finds the right skill among thousands by what the skill does, and you can edit a skill from the chat. | #449 |
| The You page | One page holds what is yours: your name and job, your connections, your sign-in and alerts, and how the app looks. Admins find "Company settings" there. | Bots 4 |
| The bot's page | A bot's page shows its instructions, goals, routines, rules and notes as plain lists. To change one, tell the bot in the chat. You can also edit the text of a goal on the page, and switch a goal or a routine on and off. When you delete a bot, the routines that it holds end with it. The other workflows that its chat made stay. | Bots 4, #593 |
| The Company layout for admins | Admins get one dark menu for the company side: Ask, Data, People, Knowledge, Workflows, Activity and Setup. "Back to chats" returns to the bots. | Bots 4 |
| Admins read every server thread | The Ask history lists the server threads of all people, each with the person who owns it and the bot that started it. An admin can read a thread of another person and cannot write to it. A bot's own chat stays private. | Bots 4 |
| Setup with the built-in DeepORG | A new install uses its own DeepORG with no URL to type. To use a DeepORG on another server, select the checkbox at Admin, Settings, DeepORG server. | Bots 4, #593 |
| Onboarding in the chat | After you set the model, the default bot of the admin runs the setup in its chat. It learns about the business, shows a form for each database, stores the description of the company and proposes the first bots. OpenNeko builds the business profile in the background. You can stop at any time, and the bot goes on from the same place. `/onboarding` opens the chats. | #593 |
| Existing chats carry over | On upgrade, your earlier chat threads and their messages stay. A thread is no bot: OpenNeko removes each bot that an earlier upgrade made from a thread and that nobody changed. | #449, #569 |

## Ask anything, get real answers

Talk to your company data the way you'd talk to an analyst. The assistant
finds the right tables on its own, double-checks its work, and presents
results as readable cards and charts — not raw data dumps.

| Feature | What it does for you | Shipped in |
|---|---|---|
| The Ask workspace | A persistent chat surface with threads, run history, and shareable per-thread URLs — your conversations with your data are first-class records, not ephemeral sessions. | #2, #4 |
| Live streaming runs | Watch the assistant work in real time — messages and tool activity stream in as they happen, and cancel takes effect instantly. The first answer text reaches the screen at most 100 ms after the model writes it; later text follows every 300 ms. When a run ends, OpenNeko stores each piece of streamed text as one row, and a tab that reconnects gets only the text it does not have. Text that could be the start of a stored secret waits until the rest arrives, so a secret split across two updates is still redacted. A table, code block or card appears only when it is complete; a small placeholder holds its place until then. When the model starts its answer again, the new text replaces the old text on the screen. A tab that was open before an upgrade keeps the first attempt until the page reloads. | #3, #5 |
| Self-correcting answers | When a query comes back wrong or empty, the assistant notices, fixes its approach, and retries — instead of handing you a broken result. | #96 |
| Checked figures and fields | OpenNeko compares each figure of an answer with the data of the turn. When a figure has no source there, the answer ends with a note that names it. A second note names each field that the answer mentions and the data does not hold. | #593 |
| Totals from all the rows | A total from a part of the rows is wrong, so OpenNeko refuses a query result that can miss rows. The agent then lets the data source compute the figure, or reads all the rows. For a short list on purpose, such as a top ten, the agent marks the query as one page. A script can read a list page by page. | #593, #595 |
| Smart discovery | The assistant learns the paths through your data that answer common questions for your role, so repeat questions get faster and more reliable. | #96 |
| Rich answer cards | Answers arrive as tables, charts, and summary cards designed for the screen you're on, not walls of text — with headings scaled for conversation, not billboards. When the model writes more than one card set, the answer shows one card with a section for each set. When a card fails its check, OpenNeko asks the model to fix it and shows "Fixing a chart" meanwhile: at most two fixes per answer, within 30 seconds, counted in the run's spend cap. A fix may change only the fields that failed the check. When a card still fails, the answer shows "A chart could not be shown", and the run's telemetry counts the fixes and the cards not shown. | #4, #78, #129 |
| On-demand data knowledge | Instead of a stale schema snapshot, the assistant carries a compact live map of your data — hub tables, join paths, query patterns — and looks up details exactly when it needs them. Answers reflect your data as it is today, at the speed of the old pre-loaded packs. Each catalog request waits up to 10 minutes, so a large catalog finishes; `OPENNEKO_KNOWLEDGE_FETCH_TIMEOUT_MS` sets the limit (`apps/openneko/internal/webfront/turnknowledge.go`). For a catalog of about 100,000 cards, `OPENNEKO_GRAPHJIN_ARTIFACT_STORE=off` on the serve service runs DeepORG with no artifact store, which keeps catalog requests fast (`apps/openneko/internal/gjhost/store.go`). After a failed refresh, the next try waits longer each time, up to 30 minutes. | #96, #129, #132 |
| Hours-saved tracking | Every answer and action estimates the specialist time it saved you. The answer footer and the action cards show it, and the Workflows page shows the hours each workflow saved in the last 30 days. | #88, #94 |
| A memory the agent keeps | Teach the assistant a fact once and it recalls it when a question needs it. A memory that a person keeps for themselves goes to that person's own layer at once, admins included. A member cannot save a team memory: the save goes to the member's own layer, and the agent says so. A team memory from an admin's chat waits until an admin confirms the full text at Settings, Approval rules; a workflow run writes no team memory. The agent saves and searches its own memory with Postgres full-text search. Connect an embedding service and it also recalls by meaning. | #17 |
| Editable business profile | The assistant's understanding of your company is right there to read — click into it and edit it like a document. | #10 |
| One runtime, any model provider | Ax is the agent runtime for every organisation. It keeps the full administrative toolset, works with Anthropic, Google, OpenAI-compatible and other providers, and prices each run from the model price list. | #3, #112, #436, #449 |
| Gemini on Vertex AI with an API key | The Google Gemini provider takes an optional GCP project ID and a region. With a project ID, OpenNeko calls Gemini on Vertex AI with an API key of that project, so an install can use its Google Cloud billing and credit with no Google credentials on the host. | Bots 2 |
| One gateway for every model call | Agent turns and the app's own short calls, such as bot names, bot instructions and conversation compaction, go through one Go gateway in `openneko serve`. It works with every Ax provider and any OpenAI-compatible URL, and the key stays in the key door of `openneko web`. The provider test in Admin, Settings now works for Ollama. | Phase 2 |
| Run without Docker | `openneko start --native` runs OpenNeko on a Linux, macOS or Windows host as plain processes, with your Postgres database by URL. `install-native.sh` installs it on Linux and macOS, `install-native.ps1` on Windows, both with no admin rights. On Linux, `server-install` runs serve and web as systemd services under one system user, and each agent turn runs in a confined runner. A supervisor starts `openneko serve` and `openneko web` again when one stops. `status`, `logs`, `stop`, `doctor`, `backup`, `restore` and `upgrade --from <release folder>` act on that install. A model server on the same host answers on `127.0.0.1`. | Phase 3 |
| The answer starts sooner | The model writes the answer at a low reasoning effort by default; the agent's own steps keep the model's effort. In the backend eval on Gemini 3.8 Flash, the answer call took 5.8 s instead of about 21 s (median, two runs of 63 cases at each level), and the pass count stayed within run-to-run noise. In 30 runs with cards on, every chart or table question still got its chart and table. An admin can raise it at Admin, Settings, Agent, Answer effort. | Phase 3 |
| A model for each task | Admins add more models and pick one for each task: agent turns, conversation compaction, bot instructions and five more. A task can name a fallback model, which answers when the first provider is down or overloaded. Each model can carry its own price. Admin, Settings, Spend shows the last 30 days of spend by task and model. | Phase 2 |
| Information-dense Compact mode | A density toggle switches the whole app between a comfortable reading layout and an information-dense operator view. | #88 |

## Connect your data

An admin connects databases and sets who can see what in Admin settings.
The admin edits no config file. Data connections are also switched from
chat: the assistant proposes, the admin approves.

| Feature | What it does for you | Shipped in |
|---|---|---|
| Chat-first data sources | Register, enable, disable, or switch your data connections by asking — the assistant proposes the change as a card, and an admin approves it. | #96 |
| Source configuration in Admin settings | An admin adds a database (PostgreSQL, MySQL, MariaDB, SQL Server, Oracle, Snowflake, Redshift, Databricks, ClickHouse, MongoDB or Cassandra), an API from its OpenAPI document with its sign-in, or files from an upload or a bucket. The admin sets who can call each API operation that changes data. The admin tests a database connection step by step, and sets each table to everyone, admins only, or nobody. Every change answers when the data engine serves it, and a change that the engine cannot load is rolled back. The config is one sealed document in OpenNeko's database, so no file holds a source password. The History section shows who changed the config, when and why, with the changed lines, and restores an earlier version. | 7.0.0 |
| A form in the chat for a database | Ask your bot to connect a database, and it shows a form in the chat. Only an admin can use it. The password goes from the form to the server, and the bot never reads it. The server tests the connection before it adds the source, and the bot gets the result in its inbox. | #593 |
| Credentials stay out of chat | Passwords and keys are never typed into the conversation. They're entered once in a secure form, referred to by name afterwards, and stored sealed — the assistant never sees the value. | #101 |
| Personal access passes | Every request to your data carries a short-lived pass identifying who's asking and what they're allowed to see — access is per-person, not one shared key. | #96 |
| Multi-tenant isolation | In shared deployments, every query is automatically fenced to your organisation's rows — no way to read a neighbour's data. | #96 |

## It works while you're away

OpenNeko isn't just question-and-answer. It runs an operating loop —
observe, understand, decide, act — watching metrics, surfacing findings,
and proposing actions, with brakes so it never runs away from you.

| Feature | What it does for you | Shipped in |
|---|---|---|
| The operating loop | Workflows observe your data on schedules, surface findings as observations, and propose actions through an approval stack — the full loop from data to decision. | #11 |
| Build workflows by chatting | Create, update, and look up workflows and approval rules in the same chat where you ask questions. An admin's chat proposes an approval rule, and the rule takes effect only when an admin confirms it at Settings, Approval rules, with the full rule and the rules it overrides in view. A workflow run proposes no rule, and a pack's rule changes only in Settings. Every artifact links back to the conversation that produced it. | #46 |
| Retire workflows by @mention | Delete a noisy or obsolete workflow mid-conversation by @mentioning it — composer autocomplete included. | #110 |
| Row-level data triggers | Workflows fire the moment a row changes — stock dips below its reorder point, an account flips to at-risk — not just on a schedule. Wired in plain language when you save the workflow. | #50, #52, #63 |
| Watchers | Set a condition in plain language — "tell me if daily orders drop below 500" — and the assistant monitors it and alerts you when it trips. | #96 |
| Outside-world triggers | External systems can ping OpenNeko to kick off a workflow — so it reacts to events, not just schedules. | #96 |
| Action receipts | When a rule auto-approves an action, the receipt doesn't vanish — every fired action has a deep-dive page showing what ran, why, and on whose authority. | #15 |
| Code actions | The assistant can file issues and draft code patches as proposals — a human always reviews and applies them. | #96 |
| Pause for today | Pause a noisy workflow for the rest of the day with one tap. Its watchers stop their queries while it is paused. It resumes on its own at midnight UTC. Turning the workflow off or uninstalling its pack ends the pause, so it stays off. | #96 |
| Safety brakes | Daily run budgets and fan-out caps mean a misbehaving workflow runs out of rope quickly instead of flooding you. | #11 |
| A failed step stays visible | When a script step of a workflow fails, the run's error names the step and the reason, on the run page, in the bot chat and in the API result (`script_step_failed`). The agent reports the failure and gives no older or changed result in its place. | Phase 3 |
| Stop a workflow run | An admin stops a scheduled, triggered, watcher or API run from its run page. The run ends as cancelled and is not tried again, and the audit chain names the admin. A batch API run that is already running ends at its runtime limit. | Phase 3 |
| "Seen 3× today" dedupe | Repeat findings collapse into one card with a counter, instead of stacking up as noise. | #96 |

## Meet your team where it works

OpenNeko lives in your chat tools, knows who's talking, and routes messages to
the right workspace.

| Feature | What it does for you | Shipped in |
|---|---|---|
| Slack & Telegram | Talk to your assistant from the tools your team already uses — replies are formatted natively for each app. Replies turn off link previews, so Slack and Telegram fetch no URL that an answer names. An admin chooses where an answer to a question in a channel or group goes: in the thread, privately to the person who asked, or in the thread only in listed channels. Workflow outputs that post to a channel follow the same rule. | #68, #96 |
| Built-in channels | Slack, Telegram and the HUD are built into the core behind one modality-free interface. A channel turns on when an admin saves its credentials in settings; no pack is needed. | #68, #70 |
| Zero-config inbound | When a channel turns on, it starts listening: inbound polling starts and the first contact binds to your workspace. No env flags. | #72 |
| It knows who's asking | Every inbound message is tied to the actual sender, so permissions and personalisation follow the person, not the channel. | #96 |
| Workspace routing | Messages from a connected Slack workspace or phone number land in the right organisation automatically. | #96 |
| Identity linking | Chat accounts link to OpenNeko accounts — automatically by matching email, or with an admin's approval. Unlinked strangers get safe, read-only treatment. | #96 |
| Channel administration from chat | Admins can list workspaces, see who's linked, and approve or revoke links — all conversationally. | #96 |
| Per-channel rendering | Answers are composed for the surface they'll appear on — cards on the web, native formatting in chat apps — from one channel-neutral brain. | #88 |

## Built for teams

Every run knows who started it and what they're allowed to do. Admin work —
people, channels, settings — happens in chat with explicit approvals.

| Feature | What it does for you | Shipped in |
|---|---|---|
| Built-in enterprise SSO | Connect Scalekit (Okta, Entra ID, Google Workspace and more behind it) or turn on email-link sign-in from settings, and "Sign in with…" lights up — no install step. | #22, #24 |
| Allowed email domains | Sign-in needs at least one allowed email domain, and an admin sets the list. A person at another domain gets no email link, and gets no new account through single sign-on. A person who has an account can still use single sign-on. | #593 |
| Real roles | Admins, members, and automated services each have distinct permissions, enforced everywhere — not just labels. | #96 |
| Every action has an owner | Whether something was started by a person in chat, a schedule, or a channel message, the record shows who and in what capacity. | #96 |
| Manage people from chat | Invite teammates, change roles, deactivate accounts — proposed by the assistant, approved by an admin. | #96 |
| Personas | Tell OpenNeko what you do in your own words — free text, not a dropdown — and it tailors its answers, language, and priorities to your role, from onboarding onwards. | #96, #120 |

## Yours and your team's knowledge

The assistant's memory, workflows and skills are personal by default and
shareable on purpose. OpenNeko records each change; it keeps no old versions.

| Feature | What it does for you | Shipped in |
|---|---|---|
| Change record | Each change to a skill, a workflow or a team memory adds a `config_change` row: who made it, what changed, when, and a short summary. OpenNeko keeps no old versions and has no undo. To try a change safely, copy the skill and edit the copy. | #96 |
| Personal workflows | Your saved workflows are yours; the team's are the team's. Same name, no collisions. A workflow that the assistant saves in your conversation is yours and runs with your access. A workflow with no owner runs only when a pack installed it or an admin adopted it for the team; an admin assigns an owner to any other one at Admin, Settings, Workflow API. API runs act with the owner's access. An admin approves one version of a workflow for API runs. When a run edits the workflow, or the owner's skills or a team skill that a script step runs changes, its API runs wait until an admin reads and approves the new version at Admin, Settings, Workflow API. | #96 |
| Personal memory layer | Correct or hide a team memory just for yourself without changing it for anyone else — and pull in team updates when you want them. | #96 |
| Your own skills | Copy any skill you can see to a new name. The copy is yours: only you see it, and you edit or delete it as you like. The team skill stays as it is. An admin can share their own skill with the team. Only an admin edits or deletes a team skill. Your conversations, your workflows and the workflow runs you start load your own skills beside the team skills your groups hold. A scheduled run of a workflow with no owner, and a pack workflow, load team skills only. | Phase 1 |
| Skill edits that stick | When the assistant changes a skill during a conversation, OpenNeko saves the change when the turn ends. An admin's change to a team skill waits at Settings, Approval rules, where an admin reads each changed line and confirms or rejects it. The card shows a text file in its declared or detected charset and names an image, PDF, font or archive by its content; OpenNeko does not propose a file that the card cannot show. A workflow run, or a run with no signed-in user, changes no team skill, and the run shows a note that says so. A member's change to a team skill goes to a private copy named after the skill and the member, for example `report-ann`, and the team skill stays as it is. A change to your own skill is saved in place, and a new skill becomes your own. | #413 |
| Promote and adopt | When a personal workflow or memory proves valuable, an admin can promote it to the whole team with full lineage of where it came from. | #96 |
| Document library | Documents and spreadsheets you upload, or attach in a conversation and add to the library, go into your private folder. The assistant finds them with file search, and each of your runs, and each run of a workflow you own, gets a read-only copy for its skills (100 MB at most). Nobody else can see them. | #220 |
| Search inside your files | The assistant searches the text of your PDF, Word, PowerPoint, Excel and CSV files, reads a whole file, and runs SQL over spreadsheet sheets to sum, count and compare. Your files stay in your private folder: nobody else's assistant can read them. The folder is on the server by default; an admin can keep the files in an S3-compatible bucket instead. | Phase 1 |
| Excel workbooks | With a sandbox connected, the assistant creates and edits Excel workbooks with formulas, styles, dates and named inputs. It calculates every formula and checks the results for errors before it gives you the file. | Phase 1 |
| Large spreadsheets | With a sandbox connected, the assistant profiles a large data sheet: it reads every row and gives the filled cells, the distinct values and the range of each column. It exports the sheet as CSV and tests on every row whether the key that it counts by repeats, so a count or a total does not count a record twice. | #585, #589 |
| Python with pandas | The sandbox has Python 3 with pandas and numpy, so the assistant can compute over exported files. | #585, #587 |
| Word documents | With a sandbox connected, the assistant creates, reads and edits Word documents with headings, lists, tables, images and page numbers. It can make its edits as tracked changes with comments, so you accept or reject each one in Word. | Phase 1 |
| PowerPoint decks | With a sandbox connected, the assistant creates, reads and edits PowerPoint decks with bullets, tables, charts, pictures and speaker notes. Give it your company template and it builds the deck from your layouts, or fills the markers in a deck you already use. | Phase 1 |
| PDF files | With a sandbox connected, the assistant reads PDFs page by page and reads scanned pages with OCR. It creates PDF reports, with ₹, Greek, Cyrillic, Chinese, Japanese and Korean text, fills and flattens forms, merges and splits files, and rotates, deletes, stamps and numbers pages. It refuses to change a signed file until you agree, and it tells you that a box on a page does not redact the text under it. | Phase 1 |
| Skills as plain files | Each skill is a folder with a plain-Markdown `SKILL.md` that any editor reads. Memories and workflows live in OpenNeko's database, and `openneko backup` holds them. | #220 |

## Security you can verify

The assistant is treated as untrusted by design: it runs no code, its tools
never hold your keys, and it leaves a tamper-evident trail you can hand to an
auditor.

| Feature | What it does for you | Shipped in |
|---|---|---|
| The agent runs no code in OpenNeko | The agent reads and writes files in its own run folder and reaches data only through the OpenNeko broker. Its terminal, the script skills and workflow script steps run in a separate sandbox service. A Docker install starts it by default. An admin can turn them off for one organization with the Terminal setting at Admin, Settings, Agent. The sandbox gets no model key and no broker token. | #82, #96, #98 |
| The terminal reaches only the hosts you list | Sandbox commands reach no host by default. An admin lists the hosts they may reach at Admin, Settings, Agent, and the egress proxy lets each run reach only those hosts. Each change of the list goes in the audit chain, and the proxy logs each connection with the run and the organization. | 6.0.0 |
| The agent never sees your keys | Model keys stay in `openneko web`. `openneko serve` gets a token for one call, and web's key door puts the key on the call to the provider ([AGENT_RUNTIME.md](AGENT_RUNTIME.md#the-key-door)). Serve removes every `*_API_KEY` variable, cloud credential, database URL and `NEKO_SECRET_KEY` from its own environment. | #82 |
| Serve cannot reach web's secrets (Linux, macOS) | `openneko serve` runs as two parts. The network part (files service, DeepORG) gets its logins at start and confines itself with Landlock on Linux and a Seatbelt profile on macOS; on Linux the turn part confines itself too. Neither can read the config folder, the serve credentials, `secrets.json` or the web admin token, write outside its folders or run a file it wrote ([AGENT_RUNTIME.md](AGENT_RUNTIME.md#serve-confines-itself-linux-and-macos)). | 6.0.0 |
| An answer cannot send data out through the browser | The web app loads images, fonts, styles, frames and data only from your install (and map tiles from OpenFreeMap). An image from another host in an answer shows as a link with its host, so opening an answer fetches nothing that the text names. A link to another host shows its real host and sends no referrer. | 6.0.0 |
| Secrets encrypted at rest | OpenNeko encrypts the tokens, passwords and keys it stores with AES-256-GCM under the install's secret key: the secrets file, the database login in `config.json`, and the settings and source secrets in the database (`apps/openneko/internal/config/crypt.go`). The DeepORG config file holds only `gjsecret://` references to DeepORG's keystore. The secret key itself is a plain file, mode 0600. | #96 |
| Approval gates | Anything that changes the world — sending, installing, configuring, inviting — becomes a proposal a human approves first, governed by per-organisation policies. | #11, #96 |
| Passkey approvals | Register a passkey on your phone or computer on your profile. From then on, each approval you give in the browser asks for that passkey, and removing your last passkey asks for it too. Approvals from Slack, Telegram and a device token work as before. The audit log records how each approval came in: passkey, session, Slack, Telegram or token. | Phase 4 |
| Dual-identity audit | Every privileged call records both the human behind it and the agent acting for them — no anonymous actions. | #96 |
| Tamper-evident log | The action trail is hash-chained: any edit or deletion after the fact is mathematically detectable. Exportable for auditors and SIEM tools. | #96 |
| Memory integrity | Stored memories are sealed against tampering and expire on schedule — a poisoned or stale note can't quietly steer the assistant. | #96 |
| Behavioral alarms | Unusual volumes — too many actions per hour, too many memory writes — raise alerts automatically. | #96 |
| Security profiles | `OPENNEKO_PROFILE` (solo, team, org or hardened; default solo) scales the behavioral alarm thresholds: `org` halves them and `hardened` quarters them. It does not change approvals. With `hardened`, `openneko web` also logs a warning at start when the model host is a public provider (`apps/openneko/internal/webfront/cronsweep.go`, `deploymentprofile.go`). | #96 |
| Audit in plain language | Ask "what did the assistant do yesterday and who approved it?" and get a readable timeline. | #96 |

## Plug in anything

Integrations are solution packs: sources, actions, workflows and skills for an
application, installed from settings or one command and governed by the same
approval policies as everything else. See [PACKS.md](PACKS.md).

| Feature | What it does for you | Shipped in |
|---|---|---|
| The MCP endpoint of the server | Connect an MCP client, for example Claude Code, to `/api/v1/mcp` and ask OpenNeko for work in plain words. Each call acts with your rights, so your data access and the company's approval rules apply as in the app. While the agent works, the endpoint sends each step and the answer text as progress messages. `delegate_task` starts new work, `continue_task` sends the next message of the same work, and `get_task_result` reads a task again. `list_workflows` and `run_workflow` cover saved workflows. A client signs in in one of two ways. A client with OAuth, for example the Claude app, needs only the address: OpenNeko is the OAuth 2.1 server of the endpoint (PKCE, Client ID Metadata Documents, Dynamic Client Registration, refresh tokens), and you approve the client in the browser. A client that takes a header uses a token that you make on your profile; a token shows once and the server keeps only its digest. Remove a client or a token on your profile. `openneko mcp add [client] [server-url]` adds the endpoint to Claude Code or OpenAI Codex over HTTP; with no address it uses the install on this machine. | Bots 1 |
| A bot answers in its own chat | A bot answers its person and does the company work itself, in one run. It has the tools of the OpenNeko agent: company data, skills, files, the terminal, workflows and actions. The run has the person's rights, so the company's data access and approval rules apply. While the bot works, a line in the chat names its step in plain words. A chat with no bot works as before. | Bots 2, #593 |
| A bot acts on an event | Tell a bot to watch a workflow. When the workflow writes a new output, the bot wakes with no message from you, reads the output and reports in its chat. Give the bot standing rules in plain words: what it may do without asking, and what it must ask you first. Under a go-ahead rule the bot approves a waiting action that you may approve yourself; your company's approver rules still apply, and an approval that needs your passkey stays with you. A waiting action shows its approval card in the bot chat. The bot's page lists its rules and the workflows it watches. | Bots 3 |
| A bot keeps notes | Tell a bot what to remember. The bot saves, changes and removes its own notes, and reads the newest ones at the start of each turn. It also searches the chats of all your bots, so it finds what you said weeks ago. | Bots 5, #593 |
| Group chats | Put several of your bots in one chat. Call a bot by @name and it answers; a bot can call another bot the same way. A message with no @name wakes no bot. | Bots 6 |
| A computer for the bots | A bot uses a web browser on a Linux desktop. Each person has one desktop for their bots, in a container of its own that reaches public sites only. Watch the screen at Chat, Your computer, and take over with your mouse and keyboard. The desktop sleeps when nobody uses it and keeps its sign-ins. A Docker install starts the service by default; `--no-computer` turns it off. | Bots 7 |
| Vault | The Vault on the You page holds the logins, cards and other secrets that your bots use for you. Tabs sort the items, a search finds one, and each item opens with its site and name. You can add an item, change a login name or a password, or remove an item. OpenNeko types a value into the browser, only on a page of the saved site over HTTPS. A secret stays out of the chat, the model and every screen. For a new account, OpenNeko makes the password and saves it. | Bots 8 |
| Reply and react | Reply to any message of a bot chat or a group chat. The reply shows the message it answers, and a click on that quote finds the message. The bot gets the quote with your message, so it knows what "this" means. React to a bot message with 👍 👎 ❤️ 😂 or 🎉. A reaction wakes no bot; the bot reads it with your next message. After a 👎, the bot asks what was wrong and keeps your correction as a note. A message that needs no answer, such as thanks, gets an emoji from the bot in place of a reply. | Bots 8 |
| A form in the chat for a secret | When a bot needs a secret from you, it shows a form in the chat. The value goes to the server and stays out of the model's context. | Bots 8 |
| Server skills and cards in a bot chat | A bot chat shows cards, for example a table or an approval. Select a skill or a workflow in a bot chat, and the bot uses it for the task. A mention shows in color. A finished answer shows no row for the steps of the bot. | Bots 8, #593 |
| Pages follow the server | The server pushes each change to the open pages and apps: a new message, a run that ends, a waiting approval. Answers stream as the model writes them. No page asks on a timer. | Bots 8 |
| Activity and Library beside the chat | A panel beside a bot's chat shows the bot's goals and routines, each with an on/off switch, the recent runs of its routines, and the state of your computer. Its Library tab lists the files that the bot wrote and the files that you attached, as Files and Media. The panel starts closed; a button in the chat header opens it. On a narrow screen the panel opens as a sheet. | Bots 9, #593 |
| A screenshot as proof | When a bot completes work in its browser, it saves a picture of the screen. The picture comes with the answer and stays in the bot's Library. | Bots 9 |
| The computer in full screen | Open your computer in full screen to read it and to use it. The Take over control stays on top. | Bots 9 |
| The bot's own files in its Library | The Library also lists each file that the bot wrote or downloaded on your computer. All your bots share one computer, so each bot shows only its own files. The browser saves each download to the bot's workspace folder with no question. | Bots 9 |
| Pictures in a chat | Attach a PNG, JPEG, GIF or WebP picture in a chat. The chat shows it, and the bot's Library lists it under Media. | Bots 9 |
| Each bot shows its own files | A bot's Library shows the work of that bot only: its own chat, its tasks, its turns in group chats and its files on the computer. A group chat has a Library of its own with the files of that group. A file shows for more than one bot only when more than one bot worked on it. | Bots 9 |
| Goals: a bot works on an outcome by itself | Tell a bot an outcome that you want reached or kept, in normal words: "revenue must grow each month". The bot takes it on, measures it, proposes steps and keeps notes with the measure. When you ask about a number that changes over time, the bot offers to take it on. A goal is one paragraph, and you or the bot can rewrite it. A bot holds 10 goals at most. | Bots 10, #593 |
| The bot asks you for authority in the chat | Each goal starts with the bot asking before each action. When a step repeats, the bot shows a form in the chat: what it wants to do with no question each time. "Allow" saves that as a go-ahead rule. "Keep asking me" changes nothing. The Activity tab shows the setting of each goal and a switch that pauses it. | Bots 10 |
| A routine checks a goal | A goal has no timer of its own. When a goal needs work at set times or on a change in the data, the bot proposes a routine for it and saves the routine when you agree. The bot also works on its goals when you talk with it and when a result in its inbox shows their state. | Bots 10, #593 |
| Pack actions as agent tools | Installed packs surface their actions directly to the assistant, governed by the same approval policies as everything else. | #24, #66 |
| API changes through DeepORG go to approval | A run that calls a mutation on an API operation that DeepORG exposes gets an approval card with the source, operation, path and body. OpenNeko sends it once after the approval, as the person who asked. A mutation that can reach a database is refused. | 6.0.1 |
| Per-person integrations | Each operator connects their own accounts (OAuth) on the /integrations page — tokens are stored per-person, never shared. | #42 |
| Device sign-in for the installed app | The app shows an eight-letter code. The person approves it on `/device` in a browser that is signed in through SSO, and the app gets a device token that works on every route a browser session reaches. Admin, Users, Devices lists every device; Revoke signs one out at once. A token also stops after 30 days without use, when its user is disabled, or when the app signs out. Only a SHA-256 digest of each token is stored, and approvals, revokes and sign-outs go into the audit chain. | Phase 2 |
| Mobile web app and Web Push | The web app installs to a phone home screen (`/manifest.webmanifest` and `/sw.js`), caches its shell for offline launch, and sends RFC 8291 + VAPID Web Push notifications when an approval waits, a chat run finishes, or a workflow needs attention. Notifications carry only a short fixed notice and a relative app path — never business numbers or run content. A user keeps at most 10 push subscriptions; a new one removes the oldest. Sign-out removes this browser's push subscription on the server. The push sender stops with an error when the stored VAPID key pair is not valid; it does not make a new pair. A question typed offline waits in this browser and sends once when the network returns. The browser stores a waiting question in clear text (local storage, under the user's own key) until the app sends it, for at most 7 days. When the session confirms a user, the app deletes the waiting questions of every other user of this browser. A question typed before the session loads waits in this tab only and goes to the first user that this tab confirms. Sign-out removes the waiting questions. When the browser cannot store them, the app keeps them in the page and says that a reload loses them. The app sends the questions of a thread in the order typed, from every thread, also while the user reads another one. The questions of a new chat go to the thread that the first one creates. While a run streams and the network is gone, the composer takes a question and queues it. A busy server (HTTP 408, 409, 425, 429 or 5xx) keeps the question to send again, after a delay that doubles each time up to 5 minutes; another refusal stays on the question with the server's reason until the user sends it again or removes it. The server makes one run, and one new thread, for each question, also when the app sends it again after a lost response. A thread runs one question at a time: while a run is queued or running, the server refuses a new one (HTTP 409, `run_in_flight`), and the app sends the question again after the Retry-After time. The app names its user in each new question and new thread; the server refuses a request for a user other than the signed-in one (HTTP 409, `user_mismatch`). | Phase 4 |
| One API contract | Every server route is under `/api/v1` and is listed in one OpenAPI file, `api/openapi.yaml`, with the access rule for each route. A test fails when a route, the file and the web app disagree. Older `/api/<path>` URLs still work, so sign-in callbacks, OAuth apps and webhooks that hold them keep working after an upgrade. | Phase 2 |
| Contract tests for every route | `packages/contract` sends at least one request to each of the operations in `api/openapi.yaml` and checks the status and the response body against the file. It also checks that a revoked device token gets 401 on every signed-in route, and that a member gets 403 on every admin route. Give it a server address and two device tokens, and it runs against any server that holds its seed data. `pnpm --filter @neko/contract local` runs it against a local server on a new database. | Phase 2 |
| Static web app and Go server | Every page renders in the static single-page app (`apps/web/dist`), and `openneko web` answers the `/api/v1` routes, serves `openneko pack` on its local admin socket, runs River background jobs, executes solution packs and pack OAuth, and sends each Ax Harness agent turn to `openneko serve`, which runs it in a confined runner. On Linux, macOS and Windows, the native install puts `openneko` and the built web app on the host with no Docker and no Node.js. The Docker images hold no Node.js either. | Phase 3 |
| Community skills | Install a skill straight from a git URL once an admin allows it; the policy is enforced at the CLI and the server. | #42, #44 |

## Install in one command, operate calmly

A single binary brings the stack up, keeps it honest, and tells you the
truth when something is wrong — in language an operator can act on.

| Feature | What it does for you | Shipped in |
|---|---|---|
| The `openneko` binary | One Go binary supervises everything: start/stop/status/logs, migrations, seeding, packs, secrets, doctor. No Node toolchain required to operate. | #26 |
| One-command install | `openneko start` brings up the full stack, the agent runtime included, with migrations applied before anything that needs them. In prod mode three core containers keep running, `web`, `openneko-serve` and `openneko-serve-keys`, after the one-shot start steps, and OpenNeko's database is a Postgres server you run, given by one URL. Start checks that database first and prints the SQL for any missing right. `openneko database move` moves an older install off its bundled database. Demo mode runs its own. | #82, #49, #54 |
| A demo with living data | The trial workspace ships with simulated sales trickling in and scripted scenarios firing, so its four workflows have something real to find. | #47, #118, #121 |
| A demo you can act on | The demo has its own operations system, the "operations" API source. Ask a bot to place a purchase order, start a work order, move stock, write to a customer or alert a team. You get an approval card, and on approval the change shows in the AdventureWorks data. Messages stay in the demo outbox; nothing leaves the stack. When no system can carry out an action, the agent says so and gives the draft. | Demo actions |
| Encrypted backups | `openneko backup` writes one file with the database and config, encrypted with AES-256-GCM. It works with the bundled database and with a database URL. `openneko restore` checks the whole file before it changes anything. With a database URL, it stops when the login owns objects that OpenNeko did not make. `upgrade` takes a backup first. | — |
| Optional services by URL | An embedding service, a sandbox service and a trace collector each connect by a URL and a key. A Docker install starts its own sandbox by default; `--no-sandbox` turns it off. The embedding service and the trace collector are off until you set them. OpenNeko works without each one: search falls back to full-text search, and the agent has no terminal. Every embedding call goes through one Go gateway in `openneko serve`. Each sandbox command carries the run's changed files there and back, so the sandbox can run on another host. The compose recipe shares one volume with the stack, `openneko-sandbox-socket`, which holds only the sandbox's socket (`recipes/sandbox/compose.yml`). | Phase 1 |
| External services on the status page | Inference, embedding, the sandbox and the file store follow one pattern: a URL, a key and a health check. Admin, Administration shows each one as On, Off or Failing. An Off service says what still works without it. | Phase 2 |
| Honest status | `openneko status` reports the stack as serving, degraded or down. A service that is starting or fails its health check, or a setup step that failed while the core stays up, reads as degraded, not down (`apps/openneko/internal/cli/status.go`). | #86 |
| Releases that gate themselves | Every release is installed and smoke-tested after it builds; a broken one is automatically demoted so installers always get the last good version. | #86, #105, #106, #107 |
| Deploys follow smoked releases | Production updates only when a release has passed its smoke — never on raw merges. Disk is garbage-collected on the way. | #116, #124, #125, #127 |
| Zero-click release cycle | Merge to main and the pipeline does the rest: version cut, binaries, images, smoke, deploy. | #16, #45, #92, #93 |
| Database password change | After an admin changes the database password, `openneko web` opens each new database connection with the new password from `config.json`. | #121, #125 |
| Survives flaky networks | Image builds retry package and file downloads. Channel polling waits longer after each failure, up to 60 seconds, and handles each update once (`apps/openneko/internal/webfront/channelloops.go`). | #80, #84 |
| Diagnosable agent failures | When an agent turn fails, the error gives the failure code and the last lines of the turn's diagnostics. A turn that runs out of time says so and names `OPENNEKO_AGENT_TURN_TIMEOUT_MS`, which sets the limit (default 9 minutes; 15 minutes for a workflow turn, `OPENNEKO_WORKFLOW_TURN_TIMEOUT_MS`) (`apps/openneko/internal/webfront/turnax.go`). | #129, #132 |

---

## Complete PR index

Every merged pull request and the top thing it shipped. Release-cut PRs
(`chore(main): release X.Y.Z`) are version bumps produced by the pipeline
and are omitted — each one corresponds to a release of the features listed
here. Some early features are gone: the plugin system, the OpenShell agent
runtime, the Hermes backend, WhatsApp, the Library's concepts and
distillation, Records, context versioning, and the briefing and dashboard pages. A note in
brackets marks each row they touch.

| PR | Date | Top feature shipped |
|---|---|---|
| #2 | 2026-05-10 | The /work chat surface: per-org isolated agent runtime with threads, runs, and a durable job lifecycle |
| #3 | 2026-05-10 | Hermes backend rewritten on ACP — live streamed message and tool events (Hermes is removed) |
| #4 | 2026-05-10 | Former Claude backend parity (retired); run-activity rendering and per-thread URLs |
| #5 | 2026-05-12 | Chat runs in-process: instant cancel, working file downloads, Hermes card fixes |
| #6 | 2026-05-12 | Self-healing database pool after shutdown — no more dead-pool cascades |
| #7 | 2026-05-12 | Former Claude SDK PATH fix (backend retired) |
| #8 | 2026-05-12 | Editorial design refresh; briefing cards open a "Deep dive" Ask thread (the briefing pages are gone) |
| #9 | 2026-05-12 | Unblocked deploys: dead branch tripping the production typecheck removed |
| #10 | 2026-05-13 | Business profile and industry insights are inline-editable documents |
| #11 | 2026-05-14 | The OUDA operating loop: workflows, observations, subscriptions, action approval stack, operator UX |
| #15 | 2026-05-15 | Action receipts — auto-fired actions get a visible, auditable deep-dive page |
| #16 | 2026-05-15 | Zero-click releases: deduped PR checks + auto-merged release PRs |
| #17 | 2026-05-16 | Embedding-backed memory the agent saves and searches by meaning (pgvector) |
| #20 | 2026-05-17 | Sandboxed plugin system: per-plugin isolation, declared egress, hot-reload registry (the plugin system is removed) |
| #22 | 2026-05-19 | Enterprise SSO as a thin contract over the plugin runtime (Scalekit-ready) (plugins are removed; SSO is built in) |
| #24 | 2026-05-19 | SSO page gating end-to-end + plugin actions exposed as agent tools (plugins are removed; pack actions are agent tools) |
| #26 | 2026-05-20 | The `openneko` Go binary: stack supervisor and plugin manager in one (the plugin manager is removed) |
| #41 | 2026-05-21 | Hermes agent updated to v0.14.0 (Hermes is removed) |
| #42 | 2026-05-21 | Per-operator OAuth (/integrations), install-policy enforcement, git-URL plugin installs (plugins are removed; git-URL skill installs remain) |
| #44 | 2026-05-21 | Removed a broken admin gate that locked operators out of install policy |
| #45 | 2026-05-21 | Supervisor smoke moved post-release — main stays green and honest |
| #46 | 2026-05-22 | Workflows and approval rules are created by chatting, with full provenance |
| #47 | 2026-05-22 | Packaged demo gains living data: sales simulator + scenario injector |
| #49 | 2026-05-22 | One migrator: the Go binary migrates everywhere (Node migrator retired) |
| #50 | 2026-05-23 | IFTTT-style triggers: workflows fire on data-source row changes |
| #52 | 2026-05-23 | DeepORG 3.18.25: column-reference comparisons for row triggers |
| #54 | 2026-05-23 | Dedicated one-shot migrate service breaks a compose dependency deadlock |
| #63 | 2026-05-24 | Data triggers fold into workflow-save — same plain-language path on both backends |
| #65 | 2026-05-24 | Deploys upgrade installed plugins to marketplace-latest (plugins are removed) |
| #66 | 2026-05-24 | Plugin action examples survive marketplace installs (small models stay accurate) (plugins are removed) |
| #68 | 2026-05-25 | Channels V2: modality-free interaction layer + live bidirectional Telegram |
| #70 | 2026-05-25 | Channel plugins install through the CLI capability path (plugins are removed; channels are built in) |
| #72 | 2026-05-25 | Channels auto-enable inbound and auto-bind on first contact |
| #74 | 2026-05-25 | README redesigned as a scannable landing page |
| #75 | 2026-05-26 | INSTALL distilled to a three-command happy path |
| #78 | 2026-06-02 | Confirmation cards, new-thread Ask, workflow management + settings polish |
| #80 | 2026-06-02 | Inbound channel polling backs off and dedupes under failure |
| #82 | 2026-06-04 | OpenShell sandboxed agent runtime — model keys never enter the box — one-command install (OpenShell is removed; `openneko serve` runs agent turns) |
| #84 | 2026-06-04 | Image builds tolerate registry flakiness (embedding prewarm retries) (the embedding container is removed) |
| #86 | 2026-06-04 | Failures made legible to non-technical operators; post-release smoke becomes a gate |
| #88 | 2026-06-04 | Compact information-dense UI, hours-saved tracking, per-channel rendering, Ask context rail |
| #90 | 2026-06-05 | Responsive/styling consistency sweep + workflow-run reliability |
| #92 | 2026-06-05 | Release auto-merge survives apostrophes in release notes |
| #93 | 2026-06-05 | All GitHub Actions on Node 24 majors ahead of the June 2026 deadline |
| #94 | 2026-06-10 | Hours saved surfaces on every Ask thread + live dashboard sparkline (the dashboard is gone) |
| #96 | 2026-06-11 | The enterprise wave (45 commits): identity & RBAC, per-person data passes, sources-mode DeepORG, context versioning, Slack & WhatsApp, security hardening (encryption, audit chain, behavioral alarms, profiles) (WhatsApp and context versioning are removed) |
| #98 | 2026-06-11 | OpenShell becomes the only agent runtime — microsandbox and in-process paths removed (OpenShell is removed) |
| #100 | 2026-06-11 | Lockfile cleanup completing the microsandbox removal |
| #101 | 2026-06-11 | Chat-first configuration of the customer data engine: sources, roles, access — credentials value-blind |
| #103 | 2026-06-11 | Runtime-flag residue cleanup + the first edition of this document |
| #105 | 2026-06-11 | Post-release smoke tests the release it just built (was frozen on a stale tag) |
| #106 | 2026-06-11 | Smoke pre-pulls the OpenShell gateway image (OpenShell is removed) |
| #107 | 2026-06-11 | Smoke pre-pull list derived from the compose files themselves — no more hardcodes |
| #108 | 2026-06-11 | Seven live-sweep fixes: plugin-base default, sandbox corpse cleanup, egress, provisioning, Hermes ACP (plugins, the agent sandbox of that time and Hermes are removed) |
| #110 | 2026-06-11 | Delete a workflow from chat by @mentioning it, with composer autocomplete |
| #112 | 2026-06-11 | Hermes gains the full neko MCP toolset via stdio bridges — chat-first admin on every backend (Hermes is removed) |
| #114 | 2026-06-12 | Agent-runtime resilience batch: bridge proxy env, broker warm-up, doc links |
| #116 | 2026-06-12 | Production runs the released compose stack — source-built deploy path retired |
| #118 | 2026-06-12 | Fresh demo boots clean in sources mode (env conflict + keystore generation fixed) |
| #120 | 2026-06-12 | Free-text personas in onboarding (solo + multi-user) and a two-card briefing grid (the briefing pages are gone) |
| #121 | 2026-06-12 | Demo seed survives the wizard's password rotation |
| #124 | 2026-06-12 | Deploys garbage-collect superseded images — no more disk-full failures |
| #125 | 2026-06-12 | Agent runs survive the setup wizard: the sandbox gateway tracks the rotated DB password (the sandbox gateway is removed) |
| #127 | 2026-06-12 | Deploys follow smoked releases, not merges |
| #129 | 2026-06-12 | Thread-scale answer surfaces, sidebar timestamps, diagnosable agent exits |
| #132 | 2026-06-12 | Agentic answers reach hand-tuned speed (join-path hubs, query pattern cards, compact digests everywhere) and the "agent died mid-run" mystery is fixed — turn timeouts are generous, configurable, and say so |
| #220 | 2026-08-18 | Document library: uploads distilled into an OKF knowledge base the assistant searches and cites (distillation is removed; uploads go to file search) |
| #449 | 2026-10-12 | Chat-first web app: personal bots with neko avatars, routines in chat, skills found by meaning, priced Ax runs |
