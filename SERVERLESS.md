# OpenNeko on serverless containers

This page tells how to run OpenNeko on Google Cloud Run, AWS ECS on Fargate
and Azure Container Apps. Use one cloud project or account for each customer.

The laptop install does not change. Every setting on this page is off until
you set it.

## What the platform does to a container

- The platform can stop the container at any time. It sends SIGTERM first.
- The platform can slow the processor when no request is open.
- The container disk is empty at each start.
- The platform can run more than one copy of the container.
- Each request has a time limit.

OpenNeko handles these facts as follows:

- An outside scheduler calls OpenNeko each minute. That call does the timed
  work that OpenNeko otherwise does on its own timers.
- Postgres holds the job queue, the runs, the DeepORG settings and the saved
  settings. A bucket holds the user files, and a bucket holds the skills,
  memory files, chat uploads and DeepORG files.
- With `OPENNEKO_SCHEDULER=external`, web stops in 8 seconds after SIGTERM.
  Jobs that do not finish go back to the queue, and a later call runs them
  again. Web then sends its last file changes to the bucket.

## The roles

| Role   | Command           | What it does |
|--------|-------------------|--------------|
| core   | `openneko web`    | The web app, the API, the jobs, the key door. It holds the model keys, the database login and the secret key. |
| runner | `openneko runner` | Agent turns, in confined runner processes. It holds no model key, no database login and no secret key. |
| data   | `openneko serve`  | User files, file search, and the DeepORG data engine as a child process. |

You can place the runner and the data role in two ways:

- **Beside web (one copy).** One `openneko serve` process does the runner
  and the data role. It runs as a second container in the same instance as
  web (Cloud Run calls this a sidecar; ECS tasks and Container Apps replicas
  hold more than one container). The two containers share one in-memory
  folder for their sockets, the agent run folders, the agent folder and the
  DeepORG folder. This is the simple setup, for max 1 copy.
- **As services of their own (more than one copy of web).** `openneko
  runner` runs as one service and `openneko serve` with no agent socket runs
  as another. Web reaches them over the network with a shared secret each.

## Environment variables

### Web (core)

| Variable | Value |
|----------|-------|
| `OPENNEKO_SCHEDULER` | `external` turns off the timers that the tick replaces. Empty or `internal` keeps the timers. |
| `OPENNEKO_JOBS_WAKE_TOKEN` | The key of the scheduler call. Web does not start in external mode without it or `OPENNEKO_TICK_OIDC_AUDIENCE`. Secret. |
| `OPENNEKO_TICK_OIDC_AUDIENCE` | Optional. Web also accepts a Google ID token with this audience on the scheduler call. Use the full tick address without the query. |
| `OPENNEKO_TICK_OIDC_EMAIL` | The service account that signs the Google ID token. Needed with `OPENNEKO_TICK_OIDC_AUDIENCE`. |
| `OPENNEKO_WEB_JOBS` | `true` (default): web works the queue between requests. `false`: only the scheduler call works the queue. |
| `PORT` | The port of web. The image sets 8080. |
| `OPENNEKO_PUBLIC_URL` | The https address of web. Chat apps and outside services use it. |
| `OPENNEKO_DATABASE_URL`, or `NEKO_PG_HOST`, `NEKO_PG_PORT`, `NEKO_PG_USER`, `NEKO_PG_PASSWORD`, `NEKO_PG_DATABASE`, `NEKO_PG_SSLMODE` | The OpenNeko database. Also for the setup jobs. Secret. |
| `OPENNEKO_SETUP_KEY` | The key of the first setup. At least 32 characters. Until the first administrator signs in, web lets in only a person who enters this key on the setup key page, and web does not start without it. The sign-in status (`/api/v1/auth/status`) and routes that check their own caller need no key: see [INSTALL.md](INSTALL.md). Secret. |
| `OPENNEKO_SECRET_KEY` | The install's secret key. It seals the saved settings. Use the same value at each start. Also for the setup jobs. Secret. |
| `OPENNEKO_STATE_STORE` | `shared` keeps the saved settings in Postgres and the agent and DeepORG folders in `OPENNEKO_STATE_BUCKET`. Empty or `local` keeps them on the local disk. |
| `OPENNEKO_STATE_STORE_ALLOW_LOCAL` | `true` lets web start with the local store on a database that a shared install used. Without it, web refuses that start. |
| `OPENNEKO_STATE_BUCKET` | The bucket for the shared folders: `s3://bucket/prefix` or `az://container/prefix`. |
| `OPENNEKO_STATE_BUCKET_ENDPOINT`, `OPENNEKO_STATE_BUCKET_REGION`, `OPENNEKO_STATE_BUCKET_KEY_ID`, `OPENNEKO_STATE_BUCKET_SECRET` | The endpoint, region and key of that bucket (see "The buckets"). Key id and secret are secrets. |
| `OPENNEKO_RUNNER_URL` | The address of the runner service, for example `https://runner.internal`. Empty keeps the runner beside web. |
| `OPENNEKO_RUNNER_SECRET` | The secret that web and the runner service share. Secret. |
| `OPENNEKO_SERVE_SOCKET` | The agent socket of a serve beside web, for example `/run/openneko/serve.sock`. Leave it empty with a runner service. |
| `OPENNEKO_KEY_DOOR_SOCKET` | The key door socket of a serve beside web, in a folder of its own. |
| `OPENNEKO_SERVE_URL` | The files part of serve: `http://127.0.0.1:8090` beside web, or the address of the data service. |
| `OPENNEKO_BUILTIN_GRAPHJIN_URL` | The DeepORG that core manages: `http://127.0.0.1:8081` beside web, or the DeepORG address of the data service. |
| `OPENNEKO_GRAPHJIN_CONFIG` | The config file path in the DeepORG folder. |
| `OPENNEKO_DATA_SECRET` | The secret that web and the data service share. Set it when serve runs in another container. Secret. |
| `OPENNEKO_INSTALL_KIND` | How the install was made: `gcp-marketplace`, `aws-marketplace` or `azure-marketplace`. The update notice shows the update steps of that kind. The templates in `deploy/` set it. |
| `OPENNEKO_UPDATE_CHECK` | `off` stops the daily check for a new release. Empty keeps the check. |
| `OPENNEKO_UPDATE_FEED` | Optional. Another release feed, such as a private mirror. Empty uses the public releases. |
| `OPENNEKO_PACK_KEY_RATE_PER_MINUTE` | Optional. The requests that one pack service key may send in a minute (default 60). |
| Model provider keys | Web only. |

### Runner service (`openneko runner`)

| Variable | Value |
|----------|-------|
| `OPENNEKO_RUNNER_SECRET` | The same secret as web. The runner does not start without it. Secret. |
| `OPENNEKO_RUNNER_ADDR` | The listen address. Without it, `PORT` sets the port on all interfaces (default 8095). |
| `OPENNEKO_AGENT_RUNS_DIR` | A folder on the in-memory volume for the turn folders. |
| `OPENNEKO_SERVE_MAX_TURNS` | Turns that one copy runs at once (default 32). |
| `OPENNEKO_SANDBOX_URL`, `OPENNEKO_SANDBOX_KEY` | The sandbox for the agent terminal. Empty turns the terminal off. The key is a secret. |

Give the runner no model key, no database login and no secret key. When its
environment holds one, it removes it at start and names it in its log.

### Data service (`openneko serve`)

| Variable | Value |
|----------|-------|
| `OPENNEKO_SERVE_CREDENTIALS` | The folder that `openneko serve-init` writes, for example `/credentials`. |
| `OPENNEKO_SERVE_ADDR` | The files port. Beside web: `127.0.0.1:8090`. As a service: `0.0.0.0:8090`. |
| `OPENNEKO_GRAPHJIN_CONFIG` | The config file path in the DeepORG folder. |
| `OPENNEKO_GRAPHJIN_ADDR` | The DeepORG port. Beside web: `127.0.0.1:8081` (8080 is the port of web). As a service: `0.0.0.0:8081`. |
| `OPENNEKO_DATA_SECRET` | The same secret as web, when serve runs in another container. Secret. |
| `OPENNEKO_FILES_BUCKET`, `OPENNEKO_FILES_BUCKET_ENDPOINT`, `OPENNEKO_FILES_BUCKET_REGION`, `OPENNEKO_FILES_BUCKET_KEY_ID`, `OPENNEKO_FILES_BUCKET_SECRET` | The bucket for user files: `s3://bucket/prefix` or `az://container/prefix`. Key id and secret are secrets. |
| `OPENNEKO_STATE_STORE`, `OPENNEKO_STATE_BUCKET` and its four settings | As a service with `OPENNEKO_DATA_SECRET`: the same values as web. The data service then gets the DeepORG folder from the bucket before DeepORG starts and keeps it in step. |
| `OPENNEKO_SERVE_SOCKET`, `OPENNEKO_SANDBOX_URL`, `OPENNEKO_SANDBOX_KEY` | Beside web only, for the agent turns. Leave them empty on a data service. |

### Setup jobs and serve-init

| Variable | Value |
|----------|-------|
| Database login, `OPENNEKO_SECRET_KEY` | As web. |
| `OPENNEKO_STATE_STORE`, `OPENNEKO_STATE_BUCKET` and its settings | For `openneko migrate state`, and for serve-init: with `shared`, serve-init lets the files role of serve read and write the file list of the shared folders. |
| `NEKO_SECRET_KEY` | In the serve-init container: writes the same key to a file. Secret. |

## The scheduler call

Call this address each minute:

```
POST https://<web address>/internal/tick?max_seconds=<seconds>
Authorization: Bearer <OPENNEKO_JOBS_WAKE_TOKEN>
```

On Google Cloud, the scheduler can send a Google ID token instead. Web
checks its signature against the Google keys, the issuer, the audience
`OPENNEKO_TICK_OIDC_AUDIENCE`, the time and the caller
`OPENNEKO_TICK_OIDC_EMAIL`.

One call does this once:

1. It adds the due scheduled jobs: routines, bot goals, workflow schedules
   and watchers.
2. It cancels runs that a stopped container left open.
3. It refreshes the pack sign-in tokens that end soon.
4. It sends again the chat app messages that did not go through, and it
   removes old message records.
5. In shared mode, at most once an hour on each copy, it removes old content
   from the state bucket (see "The stores").
6. Once a day, it checks for a new OpenNeko release.
7. With `OPENNEKO_WEB_JOBS=false`, it works the queue until the queue is
   empty, or until `max_seconds` passes (at most 3540).

Steps 2 to 6 run on a time limit of their own. A caller that stops waiting
does not stop them, so a token refresh never stops halfway.

Add `wait=false` to get the answer at once, after step 1. Web then does
steps 2 to 7 after the answer. Use it when the scheduler waits only a few
seconds (the AWS and Azure templates). Without it, the call stays open
until the work ends; use that where the open call keeps the copy running.

When the caller of a waiting call goes away during step 7, the jobs that
run go on until they end or `max_seconds` passes, and no new job starts.
When web stops, the running jobs go back to the queue, and a later call
runs them again.

Two calls at the same time are safe: a database lock lets one call do steps
2 to 6, and the queue gives each job to one copy. A missed call is safe: the
next call does the work that is due.

`GET /readyz` answers 200 when web reaches its database and is not stopping.
`openneko doctor` reports the mode and lists what a serverless install lacks.

## The stores

With `OPENNEKO_STATE_STORE=shared`:

- **Saved settings** (chat app, sign-in and pack settings, push keys) live in
  the table `state_secret`, in one row. The install's secret key seals the
  whole row, and each value inside stays sealed as in `secrets.json`. Each
  change takes a row lock, so two copies of web cannot lose a change. The
  bucket never holds a saved setting.
- **Shared folders**: the agent folder (skills, memory files, chat uploads,
  run results) and the DeepORG folder (API files, saved queries, staged file
  sources). The table `state_file` lists each file with its SHA-256. The
  bucket holds each content once, under `blobs/<sha256>`. Web gets the
  folders at start. Then it sends its changes and gets the changes of the
  other copies every 5 seconds and after each request that can change them.
  A chat turn and a workflow turn get the changes of the other copies
  before they start, and send their own changes when they end. A bot turn
  (a wake, a door call, a routine or a goal) and a background agent job
  read no shared file: a bot works from the database, and a job gets an
  empty folder. Their new files go out with the next 5-second send. When
  two copies change one file in the same 5 seconds, the later send wins.
  Web refuses to start in shared mode
  without the secret key or the bucket, or when the secret key cannot open
  the saved settings. In shared mode web records the mode in the database.
  A later start without `OPENNEKO_STATE_STORE=shared` then stops with a
  plain message.
- **A file that cannot be written**: when a copy cannot write a shared file
  (the bucket lost its content, the content does not match, or a folder
  stands at its path), the copy passes over that file and goes on. It
  still sends its own changes. `openneko doctor` and the diagnosis report
  give the count.
- **The first setup**: a cloud address is open to everyone, so a fresh
  install keeps everyone out until sign-in is on. The person who installs
  reads the setup key from the secret store, opens the address and enters
  the key. Web then sets a signed cookie for 2 hours. The first setup asks
  for sign-in before anything else. The setup key works until the first
  administrator signs in through the provider. Web answers a wrong key
  after one second, and never locks out the correct key. When 64 wrong keys
  already wait, web refuses the next wrong key at once. The audit log
  records each correct key, and the wrong keys of each address once in 10
  minutes. A laptop install that listens on 127.0.0.1 needs no setup
  key for local requests. It makes its own key for the other requests, and
  `openneko setup-key` shows it. A Docker install that `openneko start`
  runs publishes web on 127.0.0.1 until sign-in is on, so the same rule
  applies.
- **Sign-in when the settings cannot be read**: when web cannot read the
  saved settings at run time, each page and API call that needs sign-in
  gets the answer 503. The sign-in check never opens on an error.
- **Empty settings after a sign-in**: when the saved settings are empty but
  the install had settings before, web cannot tell a loss from a choice, so
  it refuses each request that needs sign-in. First try to restore the
  settings with `openneko migrate state --replace` from an install that
  holds them. When the settings are empty on purpose, a person with the
  database login and the secret key runs:

  ```
  OPENNEKO_STATE_STORE=shared OPENNEKO_SECRET_KEY=... \
  OPENNEKO_DATABASE_URL=postgres://... openneko migrate state accept-empty
  ```

  The command says what it does, then records that the settings are empty
  on purpose. Sign-in goes off, so web asks for the setup key until someone
  turns sign-in on. It changes nothing when the settings hold values.
- **Clean-up**: the tick removes content under `blobs/` that no file names
  and that is older than 24 hours, at most 1000 items in one pass, in
  batches of 50. A send holds a shared database lock and checks its content
  in the bucket under it; the clean-up holds the same lock alone, for one
  batch at a time. So a clean-up never removes content that a send names.
  A send waits at most 15 seconds for the lock. The local folders are not
  locked during calls to the bucket or the database, so a turn waits for
  the other copies' changes only up to its own time limit.
- **Rebuilt at each start**: the agent run folders, the file index and the
  serve login. They stay in the in-memory folder.

### The buckets

The bucket setting names the kind:

- `s3://bucket/prefix`: any S3 service.
  - AWS S3: no endpoint; use the task role or an access key.
  - Google Cloud Storage: endpoint `https://storage.googleapis.com`, region
    `auto`, and an HMAC key of a service account.
- `az://container/prefix`: Azure Blob Storage. The endpoint is the account
  address, `https://<account>.blob.core.windows.net`; the key id is the
  account name; the secret is the account key. The client signs each call
  with the account key. It uses the Azure Blob library that the binary
  already holds for the Snowflake driver, so it adds no dependency.

An endpoint must use https. Plain http is accepted only for localhost.

### Move a laptop install to the shared stores

Run this on the laptop, with the new database and the bucket settings set:

```
OPENNEKO_STATE_STORE=shared OPENNEKO_STATE_BUCKET=s3://bucket/state \
OPENNEKO_DATABASE_URL=postgres://... openneko migrate state
```

It reports how many settings and files it copied. It refuses to write over
shared stores that already hold state; add `--replace` to write over them.
With `--replace`, stop web first. The command checks that the secret key
opens the saved settings in the database before it writes. Then it puts the
laptop's settings and file list in place of the shared ones in one
transaction, and reads them back to check the copy.
Before it writes, a replace says what changes: the count of settings, the
sign-in provider before and after, and the files. It refuses a replace that
turns sign-in off: when the shared install has a sign-in provider and the
laptop has none, anyone who opens the address would act as the
administrator. Set up the same sign-in on the laptop first, or add
`--allow-sign-in-off`.
Then give the platform the laptop's secret key as `OPENNEKO_SECRET_KEY`. The
command names the file that holds it. Copy the database itself with
`openneko database dump` and `openneko database restore`.

## The runner service

Set `OPENNEKO_RUNNER_URL` and `OPENNEKO_RUNNER_SECRET` in web, and the same
secret in `openneko runner`. Then:

- Web opens one WebSocket connection to `/internal/runner/turn` for each
  turn. Web sends the time, a fresh random value and a proof made from the
  secret. The runner checks the proof and sends a fresh challenge on the
  new connection. Web answers with a proof that covers the challenge, and
  the runner answers with its own. Web checks that proof before it sends
  anything. So a proof that someone saw on one connection opens no other
  connection, on any copy of the runner. The secret never goes over the
  network.
- The proof does not hide the content of the connection. Use an https
  address, or a private network of the platform. The templates use plain
  HTTP inside the private network: on AWS and Azure only web can reach the
  runner port, and on Cloud Run the runner takes internal traffic only.
- Both sides send a WebSocket ping every 20 seconds, so an idle limit of a
  load balancer does not end a quiet turn. When the link drops, the turn
  ends as failed with a plain message. OpenNeko does not run that turn
  again, so no tool call runs twice.
- Web sends the start frame, then the files of the turn's folders. The
  runner writes them into a folder of its own and puts its folder paths in
  place of the paths of web, in each frame in both directions.
- Before each tool call and before the end of the turn, the runner sends
  the files that changed and names the files that went away. Before each
  tool answer, web does the same. Each side writes the files of the other
  side only inside the turn's folders. Each side refuses a path that leaves
  the folder, a path through a link, a file over 32 MB, and more than
  20000 files or 256 MB in one turn. Neither side sends a link.
- The model calls of the turn go back over the same connection to the key
  door of the copy of web that started the turn. That door accepts only the
  turn's own token. So the load balancer can send a turn to any copy of the
  runner, and the door call still reaches the right copy of web.
- The runner keeps the files of a turn only while the turn runs.

## The data role

DeepORG reads its settings from Postgres. When core changes them, DeepORG
loads them again, and core waits until DeepORG reports the new version.

Beside web, core reads that report from a state file in the shared DeepORG
folder. When serve runs in another container, set the same
`OPENNEKO_DATA_SECRET` in web and serve, and point `OPENNEKO_SERVE_URL` and
`OPENNEKO_BUILTIN_GRAPHJIN_URL` at serve. Then:

- Core reads the DeepORG state with `POST /internal/data/state` on the files
  port of serve. Core signs a fresh value and the time with the secret;
  serve refuses a call without that proof, and answers with its own proof.
  The secret never goes over the network.
- A pack with table limits installs only on a DeepORG whose address is
  `OPENNEKO_BUILTIN_GRAPHJIN_URL` and whose data service proves the secret.
- In shared mode, the data service gets the DeepORG folder from the state
  bucket before DeepORG starts. It then keeps the folder in step every 5
  seconds, as a copy of web does. A change that web makes to an API file
  reaches DeepORG within about 5 seconds.

## Two profiles

**Always on (the default: correct first).** Min 1 copy, the processor
always on. Set `OPENNEKO_SCHEDULER=external`, keep `OPENNEKO_WEB_JOBS=true`.
A long agent run goes on after its request ends. All features work.

**Scale to zero (Cloud Run only: cheap).** Min 0, the processor on only
during requests, request time limit 60 minutes. Set
`OPENNEKO_SCHEDULER=external` and `OPENNEKO_WEB_JOBS=false`, and call the
tick with `max_seconds=1740`. Cloud Scheduler stops an HTTP call at 1800
seconds, so keep `max_seconds` at 1740 or less. A chat answer goes on only while a request is
open on that copy. Slack messages, data change triggers and the knowledge
refresh do not run.

## More than one copy

**Web: max instances 1, unless all of these are true. Then use more.**

1. `OPENNEKO_STATE_STORE=shared`.
2. The runner is a service of its own: `OPENNEKO_RUNNER_URL` is set and
   `OPENNEKO_SERVE_SOCKET` is empty.
3. The data role is a service of its own: `OPENNEKO_DATA_SECRET` is set and
   `OPENNEKO_SERVE_URL` and `OPENNEKO_BUILTIN_GRAPHJIN_URL` name it.

Why this is safe:

- **Saved settings**: a row lock for each change. No change is lost.
- **Live connections**: in shared mode one copy at a time runs the chat app
  connections, the data change triggers, the knowledge refresh and (with
  the internal scheduler) the timed loops. That lease is a row in the
  table `install_state`, and the copy renews it every 10 seconds. When the
  copy stops, it gives the lease back, and another copy takes it within 10
  seconds. When the copy stops renewing, the lease ends after 30 seconds.
  So one copy follows each trigger, and the same trigger does not run
  twice. For the short time after a lost connection when two copies can
  both follow a trigger, the queue drops a second workflow run with the
  same trigger key, and a database lock wakes a bot once for one output.
- **Folders**: a chat turn and a workflow turn get the changes of the
  other copies before they start, and send their own changes when they
  end. Bot turns and background agent jobs read no shared file.
- **Turns and the key door**: a turn and its model calls stay on one
  connection to the copy of web that started it. A stop from another copy
  reaches the turn through the database.
- **Jobs and the tick**: the queue gives each job to one copy, and a
  database lock lets one tick do the sweeps.

Limits that stay:

- When two copies change one file in the same 5 seconds, the later send
  wins.
- The Concurrent jobs setting counts the turns of each copy. With 3 copies,
  up to 3 times that number of turns run at once.
- A chat app setting that a copy without the lease changes reaches the live
  connection within 30 seconds.
- Each copy of web holds its own database connections. Keep the copies
  times the connections of one copy under the limit of the database.

**Runner service: any number of copies.** Each turn stays on one connection,
and the runner keeps nothing between turns.

**Data service: max 1.** It runs one DeepORG process and one file index. Two
copies of it are not tested.

**Cloud Run: max 1 copy of web.** A Cloud Run service takes requests on one
port only, and the data service needs two (files and DeepORG). So on Cloud
Run, serve runs as a sidecar of web, and each copy of web would have its own
DeepORG and file index. Use ECS or Container Apps for more copies, where the
data service runs apart with two private ports.

## Per platform

### Google Cloud Run

- Service: web is the ingress container, serve is a sidecar that starts after
  the startup probe of web passes. Second generation execution environment.
- CPU and memory: web 1 CPU, 2 GiB; serve 1 CPU, 2 GiB.
- Concurrency: 80.
- Request time limit: 3600 seconds.
- Always on: CPU always allocated, min 1, max 1. Scale to zero: CPU only
  during requests, min 0, max 1.
- Scheduler: Cloud Scheduler HTTP job, `* * * * *`, POST
  `/internal/tick?max_seconds=1740`, attempt deadline 1800 seconds (the
  most that Cloud Scheduler allows).
- Secrets: Secret Manager for the database password, `OPENNEKO_SECRET_KEY`,
  `OPENNEKO_JOBS_WAKE_TOKEN`, the model keys and both bucket HMAC keys.
- Database: Cloud SQL for PostgreSQL 16 with `vector`, through the Cloud SQL
  connector or a private address.
- Buckets: Cloud Storage, one for user files and one prefix for the shared
  folders, through the S3 interface.
- Volumes: one in-memory volume for `/run/openneko`, the agent run folders,
  the agent folder and the DeepORG folder. No network volume.
- Ports: web 8080 (ingress). Serve 8090 and DeepORG 8081 on localhost.
- Probes: startup and readiness `GET /readyz` on 8080.
- SIGTERM: 10 seconds; web stops in 8 and sends its last changes in 1.5.
- A runner service of its own is possible (one port, WebSockets, 60-minute
  requests): a second service with `openneko runner`, internal ingress, an
  in-memory volume for `OPENNEKO_AGENT_RUNS_DIR`. It does not lift the max
  of 1, because the data role stays a sidecar.

### AWS

Use ECS on Fargate. App Runner limits a request to 120 seconds and has no
WebSockets. Lambda keeps no process between calls.

- One copy: a task with web and serve, behind an Application Load Balancer.
  Task 2 vCPU, 4 GiB. Desired 1, min 1, max 1.
- More copies: three ECS services.
  - web: 1 vCPU, 2 GiB, behind the public load balancer, min 1, max as
    needed.
  - runner: 1 vCPU, 2 GiB, behind an internal load balancer or Service
    Connect on port 8095, min 1, max as needed.
  - data: serve-init and serve, 1 vCPU, 2 GiB, Service Connect on ports
    8090 and 8081, desired 1, max 1.
- Concurrency: the load balancer sends all requests to the tasks.
- Time limit: load balancer idle timeout 3600 seconds, on both load
  balancers.
- Fargate does not slow the processor.
- Scheduler: EventBridge Scheduler or a rule, `rate(1 minute)`, to an API
  destination, POST `/internal/tick?wait=false`, connection of the API key
  type with `Authorization: Bearer <token>`. An API destination waits 5
  seconds, so keep `OPENNEKO_WEB_JOBS=true`.
- Secrets: Secrets Manager, given to the containers as secrets.
- Database: RDS for PostgreSQL 16 with `vector`.
- Buckets: S3, with the task role; no endpoint.
- Volumes: a task volume for `/run/openneko`, the agent run folders, the agent
  folder and the DeepORG folder. No EFS.
- Ports: web 8080 to the load balancer. Beside web: serve 8090 and DeepORG
  8081 on localhost.
- Probes: target group health check `GET /readyz`.
- SIGTERM: `stopTimeout` 30 seconds.

### Azure Container Apps

- One copy: a container app with web and serve in one replica, external
  ingress to web. Web 1 CPU, 2 GiB; serve 1 CPU, 2 GiB. Min 1, max 1.
- More copies: three container apps.
  - web: external ingress on 8080, min 1, max as needed.
  - runner: in an internal environment and a subnet of its own, TCP
    ingress on 8095 that only the virtual network reaches, min 1, max as
    needed. The network rules of that subnet let in only web, and stop the
    runner from reaching the database, the data service, the storage
    account and the key vault.
  - data: serve-init as an init container and serve, internal ingress on
    8090, an additional TCP port 8081 for DeepORG, min 1, max 1.
- Concurrency: HTTP scale rule of 80 requests.
- Time limit: ingress ends a request after 240 seconds, so use the always-on
  profile.
- Scheduler: a Container Apps job with a cron trigger, `* * * * *`, that runs
  `curl -fsS -X POST -H "Authorization: Bearer $TOKEN" "https://<web>/internal/tick?wait=false"`.
- Secrets: Key Vault references in the container app secrets.
- Database: Azure Database for PostgreSQL flexible server with `vector`.
- Buckets: Blob Storage with `az://container/prefix`, the endpoint
  `https://<account>.blob.core.windows.net`, the account name as the key id
  and the account key as the secret. No gateway.
- Volumes: an EmptyDir volume for `/run/openneko`, the agent run folders, the
  agent folder and the DeepORG folder. No Azure Files.
- Ports: web 8080 (target port). Beside web: serve 8090 and DeepORG 8081 on
  localhost.
- Probes: startup and readiness `GET /readyz` on 8080.
- SIGTERM: termination grace period 30 seconds.

## Setup steps for each release

Run these as one-off jobs (Cloud Run job, ECS task, Container Apps job)
before the new web starts:

1. `openneko migrate`. Web does not start on a database without the
   migrations of its release.
2. Once, when an install moves from a laptop or a server:
   `openneko migrate state`.

At each start of serve, a container writes the serve login before serve
starts: `openneko serve-init --dir /credentials --hold` on Cloud Run and ECS
(serve starts after it), or `openneko serve-init --dir /credentials` as an
init container on Container Apps. This container holds the database login
and the secret key. Serve does not. The runner needs no serve-init.

## What a deploy template must set

### All platforms

- Postgres 16 with `vector`. The database address must be a direct
  connection or a pooler in session mode, not a transaction pooler: the
  migrations, the DeepORG settings and pack changes hold session locks.
- The migrate job before each new release, and the serve-init container
  before each start of serve.
- The scheduler job: each minute, POST `/internal/tick`, header
  `Authorization: Bearer <OPENNEKO_JOBS_WAKE_TOKEN>`.
- Web: `OPENNEKO_SCHEDULER=external`, `OPENNEKO_JOBS_WAKE_TOKEN`,
  `OPENNEKO_SETUP_KEY`, `OPENNEKO_PUBLIC_URL`, the database login, `OPENNEKO_SECRET_KEY`, the
  model keys, `OPENNEKO_STATE_STORE=shared`, `OPENNEKO_STATE_BUCKET` and its
  key, `OPENNEKO_GRAPHJIN_CONFIG`, `OPENNEKO_SERVE_URL`,
  `OPENNEKO_BUILTIN_GRAPHJIN_URL`.
- Probes: `/readyz` as the startup and readiness probe of web.

### Google Cloud Run (one copy)

- Web and the serve sidecar, second generation, concurrency 80, request
  limit 3600 seconds, min 1 (always on) or 0 (scale to zero), max 1.
- CPU always allocated (always on) or only during requests (scale to zero).
- Web 1 CPU, 2 GiB; serve 1 CPU, 2 GiB.
- The in-memory volume at `/run/openneko`, in web and serve.
- Web: `OPENNEKO_SERVE_SOCKET`, `OPENNEKO_KEY_DOOR_SOCKET`,
  `OPENNEKO_SERVE_URL=http://127.0.0.1:8090`,
  `OPENNEKO_BUILTIN_GRAPHJIN_URL=http://127.0.0.1:8081`, and
  `OPENNEKO_WEB_JOBS=false` for scale to zero.
- Serve: `OPENNEKO_SERVE_SOCKET`, `OPENNEKO_KEY_DOOR_SOCKET`,
  `OPENNEKO_SERVE_CREDENTIALS`, `OPENNEKO_GRAPHJIN_CONFIG`,
  `OPENNEKO_GRAPHJIN_ADDR=127.0.0.1:8081`, the files bucket and its HMAC
  key, the sandbox settings.
- Cloud Scheduler with `max_seconds=1740` or less and a deadline of 1800
  seconds. The template refuses a higher value.
- Cloud Scheduler signs each call with a Google ID token of a service
  account of its own. Web: `OPENNEKO_TICK_OIDC_AUDIENCE`,
  `OPENNEKO_TICK_OIDC_EMAIL`.
- Buckets on Cloud Storage with the endpoint `https://storage.googleapis.com`
  and region `auto`.

### AWS ECS on Fargate

- One copy: the task as above, desired 1, max 1, with the serve socket and
  localhost settings of the Cloud Run list.
- More copies: the three services above. Web: `OPENNEKO_RUNNER_URL`,
  `OPENNEKO_RUNNER_SECRET`, `OPENNEKO_DATA_SECRET`, `OPENNEKO_SERVE_URL` and
  `OPENNEKO_BUILTIN_GRAPHJIN_URL` at the data service, no
  `OPENNEKO_SERVE_SOCKET`. Runner: `OPENNEKO_RUNNER_SECRET`,
  `OPENNEKO_AGENT_RUNS_DIR` on the task volume, the sandbox settings. Data:
  `OPENNEKO_DATA_SECRET`, `OPENNEKO_SERVE_ADDR=0.0.0.0:8090`,
  `OPENNEKO_GRAPHJIN_ADDR=0.0.0.0:8081`, `OPENNEKO_SERVE_CREDENTIALS`,
  `OPENNEKO_GRAPHJIN_CONFIG`, the files bucket, `OPENNEKO_STATE_STORE=shared`
  and the state bucket.
- Load balancer idle timeout 3600 seconds; `stopTimeout` 30 seconds.
- EventBridge with an API destination to `/internal/tick?wait=false`; keep
  `OPENNEKO_WEB_JOBS=true`.
- Buckets on S3 with the task role.

### Azure Container Apps

- One copy: web and serve in one replica, min 1, max 1, with the serve
  socket and localhost settings of the Cloud Run list.
- More copies: the three container apps above, with the settings of the ECS
  list for each role.
- Always on; termination grace period 30 seconds.
- A Container Apps job for the tick with `wait=false`; keep
  `OPENNEKO_WEB_JOBS=true`.
- Buckets on Blob Storage with `az://`, the account endpoint, the account
  name and the account key.

## Not built yet

- **More than one copy on Cloud Run.** The data service needs two ports.
- **More than one copy of the data service.** Not tested.
