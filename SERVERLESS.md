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
  settings (`OPENNEKO_STATE_STORE=shared`). A bucket holds the user files, and
  a bucket holds the skills, memory files, chat uploads and DeepORG files.
- With `OPENNEKO_SCHEDULER=external`, web stops in 8 seconds after SIGTERM.
  Jobs that do not finish go back to the queue, and a later call runs them
  again. Web then sends its last file changes to the bucket.

## The three roles

| Role   | Command          | What it does |
|--------|------------------|--------------|
| core   | `openneko web`   | The web app, the API, the jobs, the key door. It holds the model keys, the database login and the secret key. |
| runner | `openneko serve` | Agent turns, in confined runner processes. It reaches a model only through the key door of core. A runner process gets only `PATH` and `TMPDIR`. |
| data   | `openneko serve` | User files, file search, and the DeepORG data engine as a child process. |

Today the runner and the data role are one `openneko serve` process. Run it
as a second container beside web in the same instance (Cloud Run calls this a
sidecar; ECS tasks and Container Apps replicas hold more than one container).
The two containers share one in-memory folder for their sockets, the agent
run folders, the agent folder and the DeepORG folder.

Core can check a data role in another container with a shared secret (see
"The data role"). A runner as a service of its own is not built yet (see "Not
built yet").

## Environment variables

| Variable | Container | Value |
|----------|-----------|-------|
| `OPENNEKO_SCHEDULER` | web | `external` turns off the timers that the tick replaces. Empty or `internal` keeps the timers. |
| `OPENNEKO_JOBS_WAKE_TOKEN` | web | The key of the scheduler call. Web does not start in external mode without it. Secret. |
| `OPENNEKO_WEB_JOBS` | web | `true` (default): web works the queue between requests. `false`: only the scheduler call works the queue. |
| `PORT` | web | The port of web. The image sets 8080. |
| `OPENNEKO_PUBLIC_URL` | web | The https address of web. Chat apps and outside services use it. |
| `OPENNEKO_DATABASE_URL`, or `NEKO_PG_HOST`, `NEKO_PG_PORT`, `NEKO_PG_USER`, `NEKO_PG_PASSWORD`, `NEKO_PG_DATABASE`, `NEKO_PG_SSLMODE` | web, setup jobs | The OpenNeko database. Secret. |
| `OPENNEKO_SECRET_KEY` | web, setup jobs | The install's secret key. It seals the saved settings. Use the same value at each start. `NEKO_SECRET_KEY` in the serve-init container writes the same key to a file. Secret. |
| `OPENNEKO_STATE_STORE` | web, migrate job | `shared` keeps the saved settings in Postgres and the agent and DeepORG folders in `OPENNEKO_STATE_BUCKET`. Empty or `local` keeps them on the local disk. |
| `OPENNEKO_STATE_BUCKET` | web, migrate job | The bucket for the shared folders, `s3://bucket/prefix`. |
| `OPENNEKO_STATE_BUCKET_ENDPOINT`, `OPENNEKO_STATE_BUCKET_REGION`, `OPENNEKO_STATE_BUCKET_KEY_ID`, `OPENNEKO_STATE_BUCKET_SECRET` | web, migrate job | The S3 endpoint, region and HMAC key of that bucket. Without a key, web uses the AWS login of the task. Key and secret are secrets. |
| `OPENNEKO_SERVE_SOCKET` | web, serve | The agent socket in the shared in-memory folder, for example `/run/openneko/serve.sock`. |
| `OPENNEKO_KEY_DOOR_SOCKET` | web, serve | The key door socket, in a folder of its own in the shared in-memory folder. |
| `OPENNEKO_SERVE_URL` | web | The files part of serve, `http://127.0.0.1:8090`, or the address of the data service. |
| `OPENNEKO_GRAPHJIN_CONFIG` | web, serve | The config file path in the DeepORG folder. |
| `OPENNEKO_GRAPHJIN_ADDR` | serve | `127.0.0.1:8081`. The default 8080 is the port of web. |
| `OPENNEKO_BUILTIN_GRAPHJIN_URL` | web | `http://127.0.0.1:8081`, the DeepORG that core manages. |
| `OPENNEKO_DATA_SECRET` | web, serve | The shared secret of core and the data role. Set it when serve runs in another container. Secret. |
| `OPENNEKO_FILES_BUCKET`, `OPENNEKO_FILES_BUCKET_ENDPOINT`, `OPENNEKO_FILES_BUCKET_REGION`, `OPENNEKO_FILES_BUCKET_KEY_ID`, `OPENNEKO_FILES_BUCKET_SECRET` | serve | The bucket for user files, `s3://bucket/prefix`. |
| `OPENNEKO_SERVE_CREDENTIALS` | serve-init, serve | The folder that `openneko serve-init` writes, for example `/credentials`. |
| `OPENNEKO_SANDBOX_URL`, `OPENNEKO_SANDBOX_KEY` | serve | The sandbox for the agent terminal. Empty turns the terminal off. |

Model provider keys go to web only. Serve drops them from its environment.

## The scheduler call

Call this address each minute:

```
POST https://<web address>/internal/tick?max_seconds=<seconds>
Authorization: Bearer <OPENNEKO_JOBS_WAKE_TOKEN>
```

One call does this once:

1. It cancels runs that a stopped container left open.
2. It refreshes the pack sign-in tokens that end soon.
3. It sends again the chat app messages that did not go through, and it
   removes old message records.
4. It adds the due scheduled jobs: routines, bot goals, workflow schedules
   and watchers.
5. With `OPENNEKO_WEB_JOBS=false`, it works the queue until the queue is
   empty, or until `max_seconds` passes (at most 3540).

Two calls at the same time are safe: a database lock lets one call do steps
1 to 3, and the queue gives each job to one copy. A missed call is safe: the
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
  When two copies change one file in the same 5 seconds, the later send
  wins. Web refuses to start in shared mode without the secret key or the
  bucket.
- **Rebuilt at each start**: the agent run folders, the file index and the
  serve login. They stay in the in-memory folder.

The bucket client speaks S3:

- AWS S3: no endpoint; use the task role or an access key.
- Google Cloud Storage: endpoint `https://storage.googleapis.com`, region
  `auto`, and an HMAC key of a service account.
- Azure Blob Storage has no S3 interface. Run an S3 gateway (for example
  s3proxy) as one more container in the replica and set the endpoint to it.
  OpenNeko has no Azure Blob client of its own yet.

### Move a laptop install to the shared stores

Run this on the laptop, with the new database and the bucket settings set:

```
OPENNEKO_STATE_STORE=shared OPENNEKO_STATE_BUCKET=s3://bucket/state \
OPENNEKO_DATABASE_URL=postgres://... openneko migrate state
```

It reports how many settings and files it copied. It refuses to write over
shared stores that already hold state; add `--replace` to write over them.
Then give the platform the laptop's secret key as `OPENNEKO_SECRET_KEY`. The
command names the file that holds it. Copy the database itself with
`openneko database dump` and `openneko database restore`.

## The data role

DeepORG reads its settings from Postgres. When core changes them, DeepORG
loads them again, and core waits until DeepORG reports the new version.

In one instance, core reads that report from a state file in the shared
DeepORG folder. When serve runs in another container, set the same
`OPENNEKO_DATA_SECRET` in web and serve, and point `OPENNEKO_SERVE_URL` and
`OPENNEKO_BUILTIN_GRAPHJIN_URL` at serve. Then:

- Core reads the DeepORG state with `POST /internal/data/state` on the files
  port of serve. Core signs a fresh nonce and the time with the secret; serve
  refuses a call without that proof, and answers with its own proof. The
  secret never goes over the network.
- A pack with table limits installs only on a DeepORG whose address is
  `OPENNEKO_BUILTIN_GRAPHJIN_URL` and whose data service proves the secret.

## Two profiles

**Always on (the default: correct first).** Min 1 copy, the processor
always on. Set `OPENNEKO_SCHEDULER=external`, keep `OPENNEKO_WEB_JOBS=true`.
A long agent run goes on after its request ends. All features work.

**Scale to zero (Cloud Run only: cheap).** Min 0, the processor on only
during requests, request time limit 60 minutes. Set
`OPENNEKO_SCHEDULER=external` and `OPENNEKO_WEB_JOBS=false`, and call the
tick with `max_seconds=3300`. A chat answer goes on only while a request is
open on that copy. Slack messages, data change triggers and the knowledge
refresh do not run.

## More than one copy

With `OPENNEKO_STATE_STORE=shared`, the saved settings and the shared folders
are safe with more than one copy of web: no change is lost, and a copy sees
the file changes of another copy within about 5 seconds. These still pin an
install to one copy (max instances 1):

- Data change triggers: each copy holds its own live subscriptions on
  DeepORG, so each copy can start the same trigger.
- Folder changes are last-send-wins per file, and a turn on one copy can use
  a skill that another copy changed in the last 5 seconds.
- serve runs as a sidecar of each copy, so each copy has its own DeepORG
  process and its own file index.

Run max 1 until these are solved. More copies are an option for a test
install that has no data change triggers.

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
  `/internal/tick?max_seconds=3300`, header `Authorization: Bearer <token>`,
  attempt deadline 30 minutes.
- Secrets: Secret Manager for the database password, `OPENNEKO_SECRET_KEY`,
  `OPENNEKO_JOBS_WAKE_TOKEN`, `OPENNEKO_DATA_SECRET`, the model keys and both
  bucket HMAC keys.
- Database: Cloud SQL for PostgreSQL 16 with `vector`, through the Cloud SQL
  connector or a private address.
- Buckets: Cloud Storage, one for user files and one prefix for the shared
  folders, through the S3 interface.
- Volumes: one in-memory volume for `/run/openneko`, the agent run folders,
  the agent folder and the DeepORG folder. No network volume.
- Ports: web 8080 (ingress). Serve 8090 and DeepORG 8081 on localhost.
- Probes: startup and readiness `GET /readyz` on 8080.
- SIGTERM: 10 seconds; web stops in 8 and sends its last changes in 1.5.

### AWS

Use ECS on Fargate. App Runner limits a request to 120 seconds and has no
WebSockets. Lambda keeps no process between calls.

- Task: web and serve, behind an Application Load Balancer.
- CPU and memory: task 2 vCPU, 4 GiB.
- Concurrency: the load balancer sends all requests to the task.
- Time limit: load balancer idle timeout 3600 seconds.
- Desired 1, min 1, max 1. Fargate does not slow the processor.
- Scheduler: EventBridge Scheduler or a rule, `rate(1 minute)`, to an API
  destination, POST `/internal/tick`, connection of the API key type with
  `Authorization: Bearer <token>`. An API destination waits 5 seconds, so
  keep `OPENNEKO_WEB_JOBS=true`.
- Secrets: Secrets Manager, given to the containers as secrets.
- Database: RDS for PostgreSQL 16 with `vector`.
- Buckets: S3, with the task role; no endpoint.
- Volumes: a task volume for `/run/openneko`, the agent run folders, the agent
  folder and the DeepORG folder. No EFS.
- Ports: web 8080 to the load balancer. Serve 8090 and DeepORG 8081 on
  localhost.
- Probes: target group health check `GET /readyz`.
- SIGTERM: `stopTimeout` 30 seconds.

### Azure Container Apps

- Container app: web, serve and an S3 gateway in one replica, external
  ingress to web.
- CPU and memory: web 1 CPU, 2 GiB; serve 1 CPU, 2 GiB; gateway 0.25 CPU,
  0.5 GiB.
- Concurrency: HTTP scale rule of 80 requests.
- Time limit: ingress ends a request after 240 seconds, so use the always-on
  profile.
- Min replicas 1, max replicas 1.
- Scheduler: a Container Apps job with a cron trigger, `* * * * *`, that runs
  `curl -fsS -X POST -H "Authorization: Bearer $TOKEN" https://<web>/internal/tick`.
- Secrets: Key Vault references in the container app secrets.
- Database: Azure Database for PostgreSQL flexible server with `vector`.
- Buckets: Blob Storage through the gateway; set both bucket endpoints to
  `http://127.0.0.1:<gateway port>`.
- Volumes: an EmptyDir volume for `/run/openneko`, the agent run folders, the
  agent folder and the DeepORG folder. No Azure Files.
- Ports: web 8080 (target port). Serve 8090 and DeepORG 8081 on localhost.
- Probes: startup and readiness `GET /readyz` on 8080.
- SIGTERM: termination grace period 30 seconds.

## Setup steps for each release

Run these as one-off jobs (Cloud Run job, ECS task, Container Apps job)
before the new web starts:

1. `openneko migrate`. Web does not start on a database without the
   migrations of its release.
2. Once, when an install moves from a laptop or a server:
   `openneko migrate state`.

At each start of an instance, a container writes the serve login before
serve starts: `openneko serve-init --dir /credentials --hold` on Cloud Run
and ECS (serve starts after it), or `openneko serve-init --dir /credentials`
as an init container on Container Apps. This container holds the database
login and the secret key. Serve does not.

## What a deploy template must set

For each platform:

- CPU and memory of each container, as above.
- Concurrency and the request time limit.
- Min and max copies: min 1 (always on) or 0 (Cloud Run scale to zero), max 1
  (see "More than one copy").
- The processor mode: always on, or only during requests for scale to zero.
- The scheduler job: each minute, POST `/internal/tick`, header
  `Authorization: Bearer <OPENNEKO_JOBS_WAKE_TOKEN>`.
- The secrets: database login, `OPENNEKO_SECRET_KEY`,
  `OPENNEKO_JOBS_WAKE_TOKEN`, `OPENNEKO_DATA_SECRET` when serve is apart, the
  model keys, the bucket keys.
- Postgres 16 with `vector`.
- The buckets and `OPENNEKO_STATE_STORE=shared`.
- The in-memory volume, mounted in web and serve.
- Ports: 8080 public; 8090 and 8081 local.
- The migrate job and the serve-init container.
- Probes: `/readyz` as the startup and readiness probe.

## Not built yet

- **The runner as a service of its own.** Core prepares each turn's work
  folder, the skills and the uploads on its own disk, and the runner reads
  them by path. A runner in another container needs: a listen address with a
  shared secret in place of the Unix socket (the turn protocol can run over
  a WebSocket connection, and the dependency is in the repo); the turn
  folders in the start frame and the changed folders back before the exit
  frame; and the key door over an authenticated connection (the door client
  already takes any dialer). Until then, the runner stays in the instance.
- **The DeepORG folder for a data service apart.** The shared folders go to
  the bucket from web only. A data service in another container also needs
  the API files and staged file sources, so it must get the `deeporg` folder
  from the bucket.
- **An Azure Blob client.** Azure uses an S3 gateway today.
- **Removal of old content in the bucket.** Content that no file names any
  more stays under `blobs/`.
