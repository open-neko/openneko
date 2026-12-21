# Gulf Frameworks: Requirements Disposition for OpenNeko

This document maps OpenNeko features to the controls that an IT team in the
UAE or Saudi Arabia asks about when it assesses a self-hosted AI agent. It
covers the UAE Information Assurance Regulation (primary), and in shorter
sections the Dubai Information Security Regulation (DESC ISR), the UAE
Personal Data Protection Law, and the Saudi NCA Essential Cybersecurity
Controls with the Saudi PDPL transfer rule. It lists only the controls that an
on-premises agent can speak to: access control, logging and audit,
cryptography and secrets, data residency, third parties and the model
provider, change management, and incidents. Physical, training and
continuity controls, and HR controls other than the removal of access rights,
are out of scope here and stay with the customer.

> **How to read this.** OpenNeko is a self-hosted software product, not a
> complete information system. It is not certified against any framework in
> this file, and this file does not say that a deployment is compliant. The
> regulations apply to the *deploying organization*; OpenNeko is one
> component inside its boundary. Each row records which side of the
> shared-responsibility line the control sits on, what OpenNeko ships, and
> the files or documents that back the claim, so that the customer's
> assessor can check it rather than trust it.

> **Assessed deployment profile.** The rows assume the company profile of
> [CMMC.md](CMMC.md): built-in SSO sign-in (Scalekit) is on, and the identity
> provider enforces unique identities, MFA, password policy and lockout. Solo
> mode, where every request acts as the first admin, is outside this mapping.
> The rows on data residency also depend on the model provider that the admin
> picks; see [Where the data goes](#where-the-data-goes).

## Legend

| Column | Values |
|---|---|
| **Applicability** | `Product`: OpenNeko must deliver it · `Deployment`: the hosting environment/org delivers it (OS, network, physical, policy, people) · `Shared`: both contribute |
| **Status** | `✅ Shipped`: OpenNeko's product responsibility is implemented and verifiable in the codebase · `🟡 Partial`: implemented with known limits (stated in rationale) · `❌ Gap`: applicable to the product but not implemented · `Inherited`: must be implemented and evidenced by the deploying organization; this document does not assert that a particular deployment satisfies it |

---

## Where the data goes

Gulf assessors ask this first, so it comes before the tables.

| Data | Where it stays or goes | Evidence |
|---|---|---|
| OpenNeko's database, files, secrets, audit chain | The customer's own Postgres, volume or bucket, on hosts the customer picks. | `INSTALL.md` "OpenNeko's database", "Files in a bucket" |
| Customer data source logins | In the stored DeepORG config in the `_graphjin` schema, sealed with a key derived from the secret key. No config file or environment block holds them. | `GraphjinStoreSchema` in `apps/openneko/internal/db/roles.go`; `apps/openneko/internal/gjstore`; `SECRETS.md` "Data source logins" |
| Prompts, query results the agent reads, and answers | Sent to the model provider that the admin sets. A cloud provider (for example Anthropic, OpenAI, Google, Azure OpenAI, Vertex AI, OpenRouter, Hugging Face or xAI) receives them. A model server on the customer's network (Ollama, vLLM, LM Studio, or any OpenAI-compatible URL) keeps them on that network. | `apps/openneko/internal/llm/keydoor.go`, `runtime.go`; `INSTALL.md` "Pick the model provider"; `AGENT_RUNTIME.md` "The key door" |
| Gemini on Vertex AI | Called on `https://<region>-aiplatform.googleapis.com/...` with the project and region the admin enters. An empty region means `global`, which does not pin a location. The OpenAI-compatible Vertex route needs a region. | `geminiVertexBaseURL` and `VertexBaseURL` in `apps/openneko/internal/llm/runtime.go`; `AGENT_RUNTIME.md` key door table |
| Sign-in data: names, email addresses and groups | In the assessed profile, sign-in and directory sync go through Scalekit, a hosted service. Scalekit's own pages name two regions, Frankfurt (EU) and Los Angeles (NA), chosen at signup and fixed for the workspace, and a self-hosted option on an enterprise licence. They name no region in the Gulf. With email-link sign-in, the address and the link go through Resend, Postmark or SendGrid. | `adminSigninProvider` and `emailProviderKeys` in `apps/openneko/internal/webfront/adminsignin.go`; `apps/openneko/internal/webfront/directoryservice.go`; [Scalekit trust center](https://www.scalekit.com/trust-center) |
| Optional external services, off until an admin sets them | Embedding service (`NEKO_EMBEDDING_URL`), industry research (Perplexity), Slack and Telegram channels, OpenTelemetry trace export once an OTLP endpoint is set, and Web Push through the browser's push service (a fixed notice such as "An approval is waiting.", no business data). | `INSTALL.md` "Semantic search"; `TelemetryEnabled` in `apps/openneko/internal/gjhost/telemetry.go`; `apps/openneko/internal/webfront/webpush.go` |
| MCP clients that people connect | A person can connect an MCP client, for example Claude Code or OpenAI Codex, to `/api/v1/mcp`. The endpoint sends that client each step and the answer text of the work it asks for, and a client of that kind passes what it receives to its own model provider. This path does not go through the key door. Each call acts with that person's rights (T5.4.2). | `FEATURES.md` "The MCP endpoint of the server"; `apps/openneko/internal/webfront/dooroauth.go` |
| Agent actions | An action under the org's action policies (T3.2.4) can send data out. The webhook action calls a public address and refuses a private, loopback or link-local one; the code action opens an issue through the GitHub API. | `executeSendWebhook`, `webhookAddressBlocked` and `executeCodeCreateIssue` in `apps/openneko/internal/webfront/builtinactionadapters.go` |
| The bots' computer | One Linux desktop container per person that reaches public sites. What a bot types or uploads on a site goes to that site. The manager service starts the desktops, so it mounts the host's Docker socket; it runs read-only, with all capabilities dropped and no port on the host. `openneko start --no-computer` turns it off. | `apps/openneko/assets/compose/computer.yml`; `apps/openneko/internal/cli/start.go`; `FEATURES.md` "A computer for the bots" |
| The web app in the browser | Loads parts only from the install, and map tiles from OpenFreeMap. | `apps/openneko/internal/webfront/front.go`; `apps/web/src/a2ui/answer-map.tsx`; `FEATURES.md` "An answer cannot send data out through the browser" |

---

## UAE Information Assurance (Regulation v1.1 control IDs, Standard v2.1 at family level)

Control IDs below are from the UAE IA Regulation v1.1 (TDRA, March 2020), the
last version whose full control catalogue is public. The UAE Cyber Security
Council issued the UAE IA Standard v2.1 in November 2025 to replace v1.1.
Published summaries say v2.1 keeps the same 15 control families (management M1
to M6, technical T1 to T9) and reworks the controls inside them: 134 controls
and 449 sub-controls, against 188 controls in v1.1. This file does not guess
v2.1 control numbers. For v2.1, read each row at family level (T3 operations,
T4 communications, T5 access control, T6 third parties, T7 acquisition and
development, T8 incident management). If an assessor works from v2.1, the
tables can be re-keyed from their control list. Sources:
[KPMG on UAE IA v2.1](https://kpmg.com/ae/en/insights/ai-and-technology/a-bold-step-towards-cyber-resilience.html),
[UAE IA Regulation v1.1](https://government.ae/-/media/guidelines/Guidelines-2020/UAE-IA-Regulation-v11-1.pdf).
The regulation applies to UAE government entities and critical sectors. A
private manufacturer is often asked for it by a government customer or a
group IT policy.

### T3 Operations Management

| Control | Requirement | Applicability | Status | Rationale / evidence |
|---|---|---|---|---|
| T3.2.3 | Change management | Shared | 🟡 Partial | Each change of the DeepORG config adds a history row with the actor, the reason and the document; an admin restores an earlier version, and a change that DeepORG cannot load is rolled back (`History` and `Restore` in `apps/openneko/internal/gjstore/gjstore.go`; `CMMC.md` 3.4.3). Model, route and egress changes go in the audit chain (`AGENT_RUNTIME.md`). An agent change to the DeepORG config is a `source_config_admin` proposal that only an admin decides, and an admin can turn these changes off (`apps/openneko/internal/webfront/workthreads.go`; `INSTALL.md`). The approval process for infrastructure changes is the customer's. |
| T3.2.4 | Segregation of duties | Shared | 🟡 Partial | World-changing agent actions become proposals that a person approves, under per-org action policies that can name an approver group (`db/migrations/0011_action_stack.sql`; `mayDecide` in `apps/openneko/internal/webfront/decide.go`). Separation is set by policy: an approver group limits who decides, and a rule that two different people must sign off is the customer's to add (admins and group members can still approve a request they made; `mayDecide`; `CMMC.md` 3.1.4). |
| T3.4.1 | Controls against malware | Deployment | Inherited | Host anti-malware is the customer's. OpenNeko loads no plugin code, and packs install no executables (`PACKS.md`, per `CMMC.md` 3.13.13). |
| T3.5.1 | Information backup | Shared | 🟡 Partial | `openneko backup` encrypts the database dump and config with AES-256-GCM under a per-install backup key with a key ID (`apps/openneko/internal/cli/backup_archive.go`, `backup.go`). Schedule, off-site copy, restore tests and key custody are the customer's. A files bucket is backed up by the customer. |
| T3.6.2 | Audit logging | Shared | 🟡 Partial | Run, proposal, decision, execution, device, user, model, spend and workflow events go in a per-org hash chain (`db/migrations/0046_audit_chain.sql`; `appendAudit` in `apps/openneko/internal/webfront/audit.go`). If an append fails, `recordAudit` reports it and the operation still completes, so that operation has no row in the chain; the failure shows on `GET /health/security` and can call a webhook (T8.3.2). Retention follows the customer's database policy. |
| T3.6.3 | Monitoring system use | Product | ✅ Shipped | Behavior thresholds on control-plane calls per run, actions per hour and memory writes per hour raise `behavior_alert` rows and `security.behavior_threshold` events each minute (`apps/openneko/internal/webfront/cronsweep.go`, `db/migrations/0043_behavior_alerts.sql`). `OPENNEKO_PROFILE=org` halves the thresholds and `hardened` quarters them (`profileBehaviorThresholds` in `cronsweep.go`). |
| T3.6.4 | Protection of log information | Shared | 🟡 Partial | The hash chain detects an edit or a deletion that leaves a later link, appends serialize per org under an advisory lock, and the product has no API to edit or delete audit rows (`appendAudit` in `apps/openneko/internal/webfront/audit.go`). It cannot detect deletion of the tail, and the table is not immutable; database roles and external export are the customer's (`CMMC.md` 3.3.8). |
| T3.6.5 | Administrator and operator logs | Product | ✅ Shipped | Admin changes to egress, models, routes, workflow API access, devices and users go in the audit chain with the human and the agent (`db/migrations/0042_dual_identity_audit.sql`). Only an admin exports the chain (`apps/openneko/internal/webfront/workfiles.go`). |
| T3.6.7 | Clock synchronization | Deployment | Inherited | Host NTP. Audit rows use database timestamps from one Postgres. |

### T4 Communications

| Control | Requirement | Applicability | Status | Rationale / evidence |
|---|---|---|---|---|
| T4.2.1 | Information transfer | Shared | 🟡 Partial | Model calls leave only from web's key door, to the provider route the admin set; the door refuses every other path (`apps/openneko/internal/llm/keydoor.go`; `AGENT_RUNTIME.md` "The key door"). What leaves is the prompt and the data the agent read for it. A model server on the customer's network keeps it there. |
| T4.2.2 | Agreements on information transfer | Deployment | Inherited | Data processing terms with the model provider and any optional service in [Where the data goes](#where-the-data-goes). |
| T4.5.3 | Segregation in networks | Shared | 🟡 Partial | The sandbox network is internal, with no route out and no DNS for external names (`recipes/sandbox/compose.yml`; test `TestSandboxNetworkHasNoRouteOut` in `apps/openneko/assets/compose_sandbox_test.go`). The stack network, VLANs and firewalls are the customer's. |

### T5 Access Control

| Control | Requirement | Applicability | Status | Rationale / evidence |
|---|---|---|---|---|
| T5.1.1 | Access control policy | Deployment | Inherited | The customer writes the policy. OpenNeko enforces roles, groups and approval rules that the policy names (rows below). |
| T5.2.1 | User registration | Shared | 🟡 Partial | Each SSO sign-in creates or updates one `app_user` (`upsertUser` in `apps/openneko/internal/webfront/sso.go`). Scalekit directory sync brings users, groups and memberships at 00:00, 06:00, 12:00 and 18:00 UTC (`apps/openneko/internal/webfront/directoryservice.go`; `INSTALL.md`). Joiner approval and provisioning rules are the IdP's. |
| T5.2.2 | Privilege management | Product | ✅ Shipped | Distinct `admin` and `member` roles; admin routes return 403 to a member (`apps/openneko/internal/webfront/gate.go`, `policy.go`). One access table decides who reaches each route, and the contract tests send at least one request to each operation in `api/openapi.yaml` and check the status (`packages/contract`; `FEATURES.md` "Contract tests for every route"). Privileged calls record the human and the agent (`db/migrations/0042_dual_identity_audit.sql`). |
| T5.2.3 | User security credentials | Shared | 🟡 Partial | Passwords and MFA live at the IdP. OpenNeko stores device tokens and device codes only as SHA-256 digests (`db/migrations/0131_app_device.sql`), and the OAuth codes and tokens of MCP clients only as SHA-256 digests (`db/migrations/0173_door_oauth.sql`). |
| T5.2.4 | Review of user access | Shared | 🟡 Partial | Admin, Users, Devices lists every person and device (`apps/openneko/internal/webfront/adminuserlist.go`; `/api/v1/admin/devices`); Revoke signs a device out at once. Each person removes their own MCP clients and tokens on the profile page (`FEATURES.md`). The periodic review itself is the customer's process. |
| T5.4.2 | User authentication for external connections | Shared | 🟡 Partial | MCP clients sign in with OAuth 2.1 (PKCE, Dynamic Client Registration, refresh tokens), and each call acts with that person's rights (`apps/openneko/internal/webfront/dooroauth.go`; `db/migrations/0173_door_oauth.sql`; `FEATURES.md` "The MCP endpoint of the server"). The installed app uses a device code that a signed-in person approves at `/device`. OpenNeko serves plain HTTP; TLS for remote access is the customer's reverse proxy or VPN (`CMMC.md` 3.1.13). |
| T5.4.5 | Network connection control | Shared | 🟡 Partial | Sandbox commands reach only the hosts on the admin's egress list, empty by default, through the egress proxy; each list change goes in the audit chain as `agent:egress_changed` (`recipes/sandbox/README.md` "Egress"; tests `TestEgressProxyAllowsOnlyTheRunsList`, `TestEgressProxyRefusesAnEmptyList`). A webhook action refuses a private, loopback or link-local address (`webhookAddressBlocked` in `apps/openneko/internal/webfront/builtinactionadapters.go`). Beyond that, OpenNeko does not limit the traffic out of `openneko web` and `openneko serve` (`CMMC.md` 3.13.6), and the bots' computer reaches public sites. |
| T5.5.1 | Secure log-on procedures | Shared | 🟡 Partial | OIDC with a signed state cookie that the callback clears (`readAndClearState` in `apps/openneko/internal/webfront/sso.go`); HMAC-signed session cookies with a fixed 12 h lifetime (`sessionTTLSeconds` in `sso.go`; `gate.go`). A configurable log-on banner is the deployment's to add (`CMMC.md` 3.1.9). |
| T5.5.2 | User identification and authentication | Shared | 🟡 Partial | MFA is enforced at the IdP. For approvals, a person with a passkey must sign each browser approval with it, and the audit event names the method (`checkApprovalPasskey` in `apps/openneko/internal/webfront/passkey.go`; `applyDecisionWithPasskey` in `decide.go`). |
| T5.6.1 | Information access restriction | Product | ✅ Shipped | A member sees only the workflows, memories, skills and actions that their groups hold (`apps/openneko/internal/webfront/entitlements.go`, `memories.go`, `skills.go`). A user's files are readable only by that user's runs (`apps/openneko/internal/files`). Note for privacy review: an admin can read, not write, the server threads of every person, and a bot's own chat stays private (`allWorkThreads` in `apps/openneko/internal/webfront/workthreads.go`; `FEATURES.md` "Admins read every server thread"). |
| T5.6.2 | Sensitive system isolation | Product | ✅ Shipped | The agent is treated as untrusted. It runs in a confined runner, holds no model key or database login, and reaches data only through the audited tool bridge (`AGENT_RUNTIME.md`; `apps/openneko/internal/webfront/turntools.go`). Model keys stay in web's key door (`apps/openneko/internal/llm/keydoor.go`). Terminal commands run in a separate sandbox container with no route out except the egress proxy (`recipes/sandbox/compose.yml`; `CMMC.md` 3.1.3, 3.13.1). Each person's bot computer is a container of its own (`FEATURES.md` "A computer for the bots"). |

### T6 Third-Party Security

| Control | Requirement | Applicability | Status | Rationale / evidence |
|---|---|---|---|---|
| T6.2.1 | Service delivery | Deployment | Inherited | The customer picks and contracts the model provider and any optional service. With a local model and no optional service, the list shrinks to the sign-in service: Scalekit in the assessed profile, or Resend, Postmark or SendGrid for email-link sign-in (`apps/openneko/internal/webfront/adminsignin.go`). |
| T6.2.2 | Monitoring and review of third-party services | Shared | 🟡 Partial | Admin, Settings, Spend shows 30 days of spend by task and model (`spendMeterDays` in `apps/openneko/internal/webfront/adminspend.go`); the provider test and the external service checks report each service's state (`FEATURES.md` "A model for each task"; `AGENT_RUNTIME.md`). A fallback model answers when the first provider is down. Contract and security review of the provider is the customer's. |
| T6.3.2 | Service delivery agreements | Deployment | Inherited | Contract terms with each provider. |

### T7 Information Systems Acquisition, Development and Maintenance

| Control | Requirement | Applicability | Status | Rationale / evidence |
|---|---|---|---|---|
| T7.4.1 | Policy on the use of cryptographic controls | Shared | 🟡 Partial | Stored tokens, passwords and keys are encrypted with AES-256-GCM `enc:v1` (`apps/openneko/internal/config/crypt.go`; `SECRETS.md`). The DeepORG config and its history rows are encrypted too (`apps/openneko/internal/gjstore`), and so are backups (T3.5.1). OpenNeko does not encrypt other database rows or uploaded files; disk or database encryption is the customer's (`CMMC.md` 3.13.16). The Go crypto module is not a FIPS 140 validated build, and the build sets no FIPS 140 mode (`Dockerfile`; `CMMC.md` 3.13.11). TLS to users is the customer's proxy. |
| T7.4.2 | Key management | Shared | 🟡 Partial | The secret key is 32 random bytes in a mode 0600 file (`apps/openneko/internal/config/crypt.go`), or comes from a variable, a mounted file or a command, so a customer secret manager can hold it (`SECRETS.md`; `INSTALL.md` "Keep the database logins out of files"). On a Docker install the serve logins stay in a memory volume (test `TestServeLoginsAreInAMemoryVolume` in `apps/openneko/assets/compose_security_test.go`). `enc:v1` has no key identifier and no built-in rotation (`crypt.go`; `CMMC.md` 3.13.10); backup archives carry a key ID (`backup_archive.go`). |
| T7.6.4 | Information leakage | Product | 🟡 Partial | Stored secrets stay out of the model's context by design: the agent holds no key or login (T5.6.2), a bot asks for a secret with a form in the chat and the value stays on the server, and the Vault types a login only on the saved HTTPS site (`FEATURES.md` "Vault", "A form in the chat for a secret"). Separately, `openneko web` replaces each value of 8 or more characters in the secrets file with `[REDACTED]` before it stores a run event or sends it to the live stream (`apps/openneko/internal/webfront/turnscrub.go`; `SECRETS.md` "Secrets in run events"). The browser app cannot send data out through an answer (`apps/openneko/internal/webfront/front.go`; `FEATURES.md` "An answer cannot send data out through the browser"). Business data that the agent reads does go to the model provider; redaction matches stored values exactly, so an encoded or partial secret is outside its reach. |

### T8 Information Security Incident Management

| Control | Requirement | Applicability | Status | Rationale / evidence |
|---|---|---|---|---|
| T8.2.1 | Incident response plan | Deployment | Inherited | Organizational plan. OpenNeko audit export and alerts are inputs. |
| T8.2.9 | Collection of evidence | Shared | 🟡 Partial | The admin audit export and the hash chain give a timeline of who asked, what the agent did and who approved it (`apps/openneko/internal/webfront/workfiles.go`; `FEATURES.md` "Tamper-evident log", "Audit in plain language"). Chain limits as in T3.6.4. |
| T8.3.2 | Reporting information security events | Shared | 🟡 Partial | A failed audit append sets `GET /health/security` to `degraded` and can call an HTTPS webhook (`reportAuditFailure` in `apps/openneko/internal/webfront/audit.go`; `INSTALL.md` "Audit logging failure alerts"); behavior alerts dispatch events for paging (T3.6.3). Reporting to the authority is the customer's. |

### M4 / M5 Management controls

| Control | Requirement | Applicability | Status | Rationale / evidence |
|---|---|---|---|---|
| M4.4.3 | Removal of access rights | Shared | 🟡 Partial | Disabling a user ends their session on the next request and stops their device tokens and their MCP client tokens (`currentUser` in `apps/openneko/internal/webfront/users.go`; `gate.go`; `dooroauth.go`). With Scalekit directory sync on, each sync (four a day) disables a person whom the directory no longer lists as active (`apps/openneko/internal/webfront/directoryservice.go`). Without it, an IdP removal blocks the next sign-in, and an admin disables the user to end the session and the device tokens. IdP deprovisioning is the customer's. |
| M5.2.4 | Data protection and privacy | Shared | 🟡 Partial | Self-hosting keeps OpenNeko's own data on the customer's hosts. The model provider choice decides where prompts go (see [Where the data goes](#where-the-data-goes)). The admin read access to server threads (T5.6.1) needs a line in the customer's employee privacy notice. |

---

## Dubai Information Security Regulation (DESC ISR v3)

The ISR applies to Dubai Government Entities. A supplier to one is not in
scope by itself; the entity's applicability review decides. DESC lists the
ISR as a regulation of thirteen domains in three classes (Governance,
Operation, Assurance). DESC announced version 3.0; some vendor guides cite 3.1.
The domain names below come from a vendor guide and are given at domain level
only.

| Domain | Requirement area | Applicability | Status | Rationale / evidence |
|---|---|---|---|---|
| Access Control | Identity, privilege, review | Shared | 🟡 Partial | Same evidence as UAE IA T5 rows. |
| Operation, Systems and Communication Management | Logging, monitoring, backup, change | Shared | 🟡 Partial | Same evidence as UAE IA T3 and T4 rows. |
| Information Systems Acquisition, Development and Management | Cryptography, secure development | Shared | 🟡 Partial | Same evidence as UAE IA T7 rows. |
| Incident and Problem Management | Detection, evidence | Shared | 🟡 Partial | Same evidence as UAE IA T8 rows. |
| Cloud Security | Cloud services and data location | Deployment | Inherited | OpenNeko needs no cloud service. A cloud model provider or a hosted install is a cloud service that the entity assesses. |

---

## UAE Personal Data Protection Law (Federal Decree-Law No. 45 of 2021)

| Article | Requirement | Applicability | Status | Rationale / evidence |
|---|---|---|---|---|
| Art. 9 | Notify a personal data breach | Deployment | Inherited | The audit export gives the timeline that a notice needs; the notice is the controller's. |
| Arts. 13 to 17 | Data subject rights: access, transfer of the data, correction, erasure, restriction, stopping of processing | Shared | 🟡 Partial | A person deletes their own chat threads (`apps/openneko/internal/webfront/workthreads.go`) and their own memories (`apps/openneko/internal/webfront/memories.go`); an admin reads every person's server threads (T5.6.1) and disables a user (M4.4.3). A one-step export or erasure of one person's data across chats, memories, files and the audit chain would complete this row; today the controller answers it from the database. |
| Art. 18 | Objection to automated processing, including profiling | Shared | 🟡 Partial | An agent action that changes something is a proposal that a person decides, under the org's action policies (T3.2.4), and the audit export shows who approved it (T8.2.9). A go-ahead rule lets a bot approve an action for its person (`FEATURES.md` "A bot acts on an event"), so whether a person reviews a decision that affects a data subject is set by the customer's policies. |
| Art. 20 | Security of personal data | Shared | 🟡 Partial | Product rows above. The app encrypts secrets, the DeepORG config and backups (T7.4.1); encryption of other database rows and files at rest is the customer's. |
| Arts. 22 and 23 | Transfer of personal data outside the State | Shared | 🟡 Partial | Personal data leaves the host by the paths in [Where the data goes](#where-the-data-goes): the model provider, the sign-in service, the optional services an admin turns on, MCP clients that people connect, agent actions and the bots' computer. With a model server in the UAE and none of the other paths in use, only sign-in data leaves the State. With a cloud provider, the controller decides the transfer basis. For Gemini on Vertex AI an empty region means `global`, which does not pin a location (`geminiVertexBaseURL` in `apps/openneko/internal/llm/runtime.go`). |

---

## Saudi NCA Essential Cybersecurity Controls (ECC-2:2024)

ECC-2:2024 applies to Saudi government entities and to private entities that
own, operate or host Critical National Infrastructure. ECC-2 removed its data
localization control and passed the subject to the National Data Management
Office at SDAIA; it tells entities to refer to that office on data localization
before they act.

| Control | Requirement | Applicability | Status | Rationale / evidence |
|---|---|---|---|---|
| 1-6-2 | Security review of changes | Shared | 🟡 Partial | UAE IA T3.2.3. |
| 1-6-3 | Secure development of software: coding standards, trusted and licensed libraries, testing, review before launch | Shared | 🟡 Partial | The control covers the entity's own software projects. For OpenNeko as acquired software, the repository shows its dependencies recorded in lock files (`apps/openneko/go.sum`, `pnpm-lock.yaml`), the third-party software it ships and the licence terms (`THIRD_PARTY_LICENSES.md`), tests on each pull request (`.github/workflows/pr-checks.yml`), and contract tests for every route in `api/openapi.yaml` (`packages/contract`). The repository has no systematic dependency or container vulnerability scanning (`CMMC.md` 3.14.1). The entity's own development and its review before go-live are the customer's. |
| 2-2-3 (2.2.3.2) | MFA for remote and privileged access | Shared | 🟡 Partial | MFA at the IdP; passkey for approvals (UAE IA T5.5.2). |
| 2-2-3 (2.2.3.3, 2.2.3.4) | Least privilege, segregation of duties, privileged access management | Shared | 🟡 Partial | Roles, groups and approval gates (UAE IA T5.2.2, T3.2.4). No two-person rule (`mayDecide` in `apps/openneko/internal/webfront/decide.go`). |
| 2-2-3 (2.2.3.5) | Periodic review of identities and access | Shared | 🟡 Partial | Users and devices lists with revoke (UAE IA T5.2.4). |
| 2-7-2 | Protect data by classification | Deployment | Inherited | OpenNeko has no data classification labels. Group grants on sources and tables limit who reads what (`FEATURES.md` "Connect your data"). |
| 2-8-3 (2.8.3.1) | Cryptography per the NCA National Cryptographic Standards | Product | 🟡 Partial | OpenNeko uses AES with a 256-bit key in GCM mode, SHA-256, HMAC-SHA-256 and HKDF from the Go standard library (`apps/openneko/internal/config/crypt.go`, `apps/openneko/internal/cli/backup_archive.go`). The National Cryptographic Standards (NCS-2:2025) name each of these: AES, GCM, SHA2-256, HMAC and HKDF. The standard has two levels, MODERATE and ADVANCED, and ECC asks for the level that fits the data; which level each use meets is not yet checked. |
| 2-8-3 (2.8.3.2, 2.8.3.3) | Key lifecycle; encryption in transit and at rest | Shared | 🟡 Partial | UAE IA T7.4.1 and T7.4.2. `openneko database` flags a Postgres URL without `sslmode=verify-full` as a warning (`apps/openneko/internal/cli/database.go`). |
| 2-9 | Backup and recovery | Shared | 🟡 Partial | UAE IA T3.5.1. |
| 2-10-3 | Vulnerability assessment, remediation and patch management | Shared | 🟡 Partial | Release and post-release smoke workflows give a path to publish and deploy a fix (`.github/workflows/release-please.yml`, `post-release-smoke.yml`, `deploy.yml`), and `openneko upgrade` applies a release (`INSTALL.md` "Upgrade"). `scripts/check-trust-floors.sh` fails a pull request that drops a runtime, image or CA bundle below the release that distrusts a compromised CA. The repository has no systematic dependency or container vulnerability scanning and no advisory feed (`CMMC.md` 3.11.3, 3.14.1, 3.14.3). Scanning the deployed system, testing a fix outside production and following advisories are the customer's. |
| 2-12-3 (2.12.3.1, 2.12.3.2) | Event logs for critical assets and privileged accounts | Product | ✅ Shipped | Dual-identity hash-chained audit of privileged calls (UAE IA T3.6.5). |
| 2-12-3 (2.12.3.3, 2.12.3.4) | SIEM collection and continuous monitoring | Shared | 🟡 Partial | Audit export, stderr security events and the health route feed a SIEM; the SIEM is the customer's. |
| 2-12-3 (2.12.3.5) | Keep event logs at least 12 months | Deployment | Inherited | Normal operation never deletes audit rows (`db/migrations/0046_audit_chain.sql`; `apps/openneko/internal/webfront/audit.go`). `openneko restore` drops the database before it restores a backup, so audit rows written after that backup are lost unless exported first (`apps/openneko/internal/cli/restore.go`). The customer keeps the database and exports for 12 months. |
| 2-13-3 | Incident response, classification, reporting to the NCA | Deployment | Inherited | UAE IA T8 rows. |
| 4-1-2 (4.1.2.1) | Third-party non-disclosure and secure removal of data at end of service | Deployment | Inherited | Applies to the model provider and optional services; terms are the customer's. |
| 4-2-3 | Protection and return of data held by cloud and hosting providers | Deployment | Inherited | Applies when the model provider or the host is a cloud service. A local model and on-premises host avoid it. |

**Saudi PDPL, Article 29.** A controller transfers personal data outside the
Kingdom only for the purposes and under the conditions in Article 29 and the
Regulation on Personal Data Transfer outside the Kingdom. Sending a prompt
with personal data to a model provider outside the Kingdom is such a
transfer. The paths by which data leaves the host are in
[Where the data goes](#where-the-data-goes). A model server inside the Kingdom
removes the prompt transfer. Sign-in data still goes to the sign-in service
(Scalekit in the assessed profile), which is hosted outside the Kingdom.

---

## Summary of open product responsibilities

This list is limited to rows whose applicability is `Product` and whose status
is not `✅ Shipped`. Shared and inherited requirements stay visible in the tables
above but are not labeled as OpenNeko product gaps. Where prompts go depends
on the model provider that the admin picks; see
[Where the data goes](#where-the-data-goes).

1. **T7.6.4, Partial:** values of 8 or more characters in the secrets file are replaced with `[REDACTED]` in run events, but business data that the agent reads goes to the model provider, and redaction matches stored values exactly, so an encoded or partial secret is outside its reach.
2. **2-8-3 (2.8.3.1), Partial:** the algorithms in use (AES-256-GCM, SHA-256, HMAC-SHA-256, HKDF) are named in the NCA National Cryptographic Standards; which of its two levels each use meets is not yet checked.

## Verify before merge

- UAE IA Standard v2.1 (UAE Cyber Security Council, November 2025): family
  structure confirmed from secondary sources (M1 to M6, T1 to T9); the control
  catalogue is not public. Re-key from an assessor's control list.
- DESC ISR: domain names come from a vendor guide; check them against the DESC text.
- UAE PDPL: status of the Executive Regulations (not issued as of mid-2026).
- Saudi PDPL Article 29 wording against the SDAIA text.
- Sign-in data path: Scalekit's pages name Frankfurt and Los Angeles only (read
  2026-12-18); confirm with Scalekit, and check where Resend, Postmark and
  SendGrid run.
- NCA National Cryptographic Standards: the 2-8-3 (2.8.3.1) row was checked by
  algorithm name against the Arabic edition of NCS-2:2025. Check which level
  each use meets, and confirm that NCS-2:2025 is the version in force.
- UAE PDPL Arts. 13 to 18: the article content comes from a law-firm summary;
  check it against the official text.

*Last reviewed: 2026-12-18, against the source of release 7.3.1. Gulf references: UAE IA Regulation v1.1 (TDRA, 2020); UAE IA Standard v2.1 (UAE Cyber Security Council, November 2025; family level only);
UAE Federal Decree-Law No. 45 of 2021; NCA ECC-2:2024; NCA National
Cryptographic Standards (NCS-2:2025); Saudi PDPL and its
Transfer Regulation; DESC ISR v3.*
