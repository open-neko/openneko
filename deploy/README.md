# Install OpenNeko in your own cloud

Each folder installs OpenNeko in one customer's own cloud project or
account. The customer owns and runs the install. [SERVERLESS.md](../SERVERLESS.md)
describes the roles, the settings and the rules that the templates follow.

| | Google Cloud | AWS | Azure |
|---|---|---|---|
| Folder | [`gcp/cloud-run`](gcp/cloud-run) | [`aws`](aws) | [`azure`](azure) |
| Form | Terraform | CloudFormation | Bicep, built to an ARM template |
| Containers | Cloud Run | ECS on Fargate | Container Apps |
| Database | Cloud SQL for PostgreSQL 16 | RDS for PostgreSQL 16 | PostgreSQL flexible server 16 |
| Bucket | Cloud Storage (S3 interface, HMAC key) | S3 (task role) | Blob Storage (`az://`) |
| Secrets | Secret Manager | Secrets Manager | Key Vault |
| Scheduler | Cloud Scheduler | EventBridge API destination | Container Apps job |
| Public address | run.app or your domain | Your domain (required) | Container Apps address or your domain |
| Copies of web | 1 | 1, more possible | 1, more possible |
| Rough cost a month | USD 200 to 290 | USD 190 to 285 | USD 210 to 330 |

The cost ranges come from list prices when the pages were written. Each
README gives the assumptions. Model provider calls are billed by the
provider.

## The roles

- **web** (`openneko web`): the app, the API, the jobs and the key door. It
  holds the database login, the secret key and the model keys.
- **runner** (`openneko runner`): agent turns. It holds no model key, no
  database login and no secret key.
- **data** (`openneko serve`): user files, file search and the DeepORG data
  engine.

## What is the same

- PostgreSQL 16 with `vector`, with no public address.
- A private bucket for user files (`files/`) and the shared folders
  (`state/`), with `OPENNEKO_STATE_STORE=shared`.
- Generated secrets that no output prints.
- `openneko migrate` runs before the new web starts.
- A scheduler calls `POST /internal/tick` each minute with the tick token.
- `GET /readyz` is the probe of web.
- Logs go to the log service of the cloud.
- `OPENNEKO_INSTALL_KIND` names the marketplace, so the update notice
  shows the right update steps.
- The model provider key is not a template input. The administrator adds
  it in the settings after the install.

## What differs

- **Cloud Run: max 1 copy of web.** A Cloud Run service takes requests on
  one port. The data role needs two (files and DeepORG), so it runs beside
  web in each instance. Two instances would each run their own DeepORG and
  file index. On AWS and Azure, the data role runs as a service of its own
  with two private ports. There, web can run more copies.
- **AWS needs a domain.** The load balancer gets its TLS certificate only
  for a domain that you own.
- **The migration step.** Google Cloud runs it as Cloud Run jobs before the
  service changes. AWS and Azure run it in a first container of each task
  or replica.

## After an install

1. Open the address.
2. Create the administrator.
3. Open the settings and add the model provider key.

## On a laptop or a server

The fourth path needs no cloud: install the `openneko` command and run
`openneko start`. See [INSTALL.md](../INSTALL.md). [`gcp/`](gcp) also holds
a Terraform module for one Compute Engine VM with Docker.

## Checks

`.github/workflows/deploy-templates.yml` checks the templates offline on each
change: `terraform fmt` and `terraform validate`, `cfn-lint`, `bicep lint`
and `bicep build`, and `deploy/templates.test.mjs`. The test fails when a
template lacks a variable that SERVERLESS.md requires.
