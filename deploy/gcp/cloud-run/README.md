# OpenNeko on Google Cloud Run

This Terraform module installs OpenNeko in your own Google Cloud project. It
follows [SERVERLESS.md](../../../SERVERLESS.md). The folder above holds a
different install: one Compute Engine VM with Docker.

## What it creates

- A Cloud Run service with three containers in one instance:
  - `web` (`openneko web`), the public https address.
  - `serve-keys` (`openneko serve-init --hold`). It writes the serve login
    into an in-memory volume.
  - `serve` (`openneko serve`): user files, file search, agent turns and the
    DeepORG data engine.
- Min 1 and max 1 instance, CPU always on, concurrency 80, request limit
  3600 seconds, second generation. Startup and readiness probe `GET /readyz`.
- Two Cloud Run jobs that run before the service takes traffic: `migrate`
  (`openneko migrate`) and `setup` (`openneko serve-init`). Terraform starts
  them again when the image tag changes.
- Optional: a Cloud Run service for the agent runner, with internal ingress
  and a Cloud NAT for the web egress.
- Cloud SQL for PostgreSQL 16 with a private address only, TLS only, daily
  backups and point-in-time recovery. OpenNeko adds the `vector` extension.
- A VPC, a subnet for Cloud Run (Direct VPC egress) and the private service
  connection to Cloud SQL.
- One Cloud Storage bucket with public access prevention. User files go
  under `files/`, the shared folders under `state/`. OpenNeko reaches it
  through the S3 interface with an HMAC key of a service account that can
  only use this bucket.
- Secret Manager secrets with generated values: the database password, the
  install secret key, the tick token, the runner secret and the HMAC key.
- A Cloud Scheduler job that calls `POST /internal/tick` each minute with
  a Google ID token of the tick service account. Web checks the token.
- Five service accounts: web, runner, setup jobs, bucket key and tick. Each
  reads only its own secrets.
- An Artifact Registry remote repository that copies the images from
  `ghcr.io/open-neko`, because Cloud Run does not pull from ghcr.io.

Logs go to Cloud Logging. `OPENNEKO_INSTALL_KIND` is `gcp-marketplace`, so
the update notice in OpenNeko shows the Google Cloud update steps.

## Why one copy

Cloud Run gives a service one port. The data service needs two (files and
DeepORG), so `serve` runs beside web in each instance. Two instances would
each run their own DeepORG and file index. So max is 1. Use AWS or Azure
when you need more copies of web.

## Inputs

| Input | Default | What it does |
|-------|---------|--------------|
| `project_id` | none | The project for OpenNeko. Use one project for each customer. |
| `region` | `us-central1` | The region of all resources. |
| `name_prefix` | `openneko` | The prefix of each resource name. |
| `image_tag` | `v7.3.2` | The OpenNeko release. |
| `domain` | empty | Optional. Your own domain. Empty uses the run.app address. |
| `image_registry` | empty | Advanced. A registry folder with the images. |
| `image_digests` | empty | Advanced. The digest of each image (`web`, `serve`, `cli`). A digest pins the image. |
| `runner_service` | `false` | Advanced. The agent runner as a service of its own. |
| `deletion_protection` | `true` | Protects the database and the service. |

The model provider key is not an input. The administrator adds it in
OpenNeko after the install.

## What it costs

A rough range for one month, from Google Cloud list prices in `us-central1`
when this page was written. Check the Google Cloud pricing calculator for
your region.

| Part | Assumption | Per month |
|------|------------|-----------|
| Cloud Run | 3 vCPU and 4.5 GiB, always on | USD 150 to 200 |
| Cloud SQL | 1 vCPU, 3.75 GB, 10 GB SSD, backups | USD 50 to 70 |
| Bucket, secrets, scheduler, registry, logs | Light use | USD 5 to 20 |
| **Total** | | **USD 200 to 290** |

The optional runner service adds about USD 70 to 110 (one always-on
instance and Cloud NAT). Model provider calls are billed by the provider.

## Install

```sh
terraform init
terraform apply -var project_id=<your-project>
```

Terraform keeps the generated secrets in its state. Keep the state in a
private bucket with restricted access, or use Infrastructure Manager.

## First install checklist

- Pin the images. A release tag can move. Get the digest of each image
  with `docker buildx imagetools inspect ghcr.io/open-neko/neko-web:<tag>`
  (and `neko-serve`, `neko-cli`), and give the three digests in `image_digests`.
- Cloud Run starts web before `serve-keys` has written the serve login,
  because `serve-keys` has no port for a startup probe. Serve waits up to
  60 seconds for the login. When serve stops with "the serve credentials
  are not in /credentials", read the log of `serve-keys`.

## After the install

Until sign-in is on, OpenNeko lets in only a person who has the setup key.

1. Run the command of the `setup_key_command` output. It prints the setup key.
2. Open the `url` output. Enter the setup key.
3. Turn on email-link sign-in. Give the sender address, the key of your
   email service (Resend, Postmark or SendGrid) and your own email address.
4. Open the sign-in link that OpenNeko emails you. From now on, the setup
   key gives no access.
5. Finish the setup: connect your data and add the model provider key.

For your own domain, add the DNS records of the `domain_records` output.
Cloud Run domain mapping is not available in every region.

## Update to a new version

Set `image_tag` to the new release and run `terraform apply`. The `migrate`
and `setup` jobs run first. Then Cloud Run starts the new revision.

## Remove

1. Set `deletion_protection = false` and run `terraform apply`.
2. Empty the bucket: `gcloud storage rm --recursive gs://<bucket>/**`.
3. Run `terraform destroy`.

Before you remove it, keep a copy of the secret key (output
`secret_key_secret`) and a database export if you want to restore later.

## Security notes

- The database has no public address. The bucket has no public access.
- The public address uses TLS (run.app or your domain).
- Containers get secrets from Secret Manager, not as clear values.
- Cloud Scheduler sends a Google ID token, so no tick secret is in the
  scheduler job. Web accepts only a token for the tick address, signed by
  Google for the tick service account. Web still accepts the tick token
  from Secret Manager for a call by hand.

## Confirm against the current marketplace docs before listing

- Google Cloud Marketplace accepts Terraform modules for VM products through
  Infrastructure Manager. Confirm that it accepts a Cloud Run product in
  this form, and which metadata files (`metadata.yaml`,
  `metadata.display.yaml`) and input names it requires.
- Confirm where the listing must host the images. The marketplace can
  require its own Artifact Registry; then set `image_registry`.
- Confirm that the Marketplace service account has the roles to enable the
  APIs and create each resource here.
