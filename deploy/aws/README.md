# OpenNeko on AWS (ECS on Fargate)

This CloudFormation template installs OpenNeko in your own AWS account. It
follows [SERVERLESS.md](../../SERVERLESS.md).

## What it creates

- A VPC with two public and two private subnets, one NAT gateway and an S3
  gateway endpoint.
- An Application Load Balancer with HTTPS (TLS 1.2 and 1.3), an ACM
  certificate for your domain and a redirect from HTTP. Idle timeout 3600
  seconds.
- An ECS cluster with three Fargate services in the private subnets:
  - `web` (`openneko web`) behind the load balancer. Health check
    `GET /readyz`.
  - `runner` (`openneko runner`), reached at
    `runner.<prefix>.internal:8095`.
  - `data` (`openneko serve` with DeepORG), reached at
    `data.<prefix>.internal` on 8090 and 8081. Max 1 task.
- In the web task and the data task, a first container runs
  `openneko migrate` and ends before the other containers start. A database
  lock lets one task at a time run it. The data task then runs
  `openneko serve-init` and keeps the serve login in a task volume.
- RDS for PostgreSQL 16 in the private subnets: encrypted, no public
  address, TLS only, 7 days of backups, deletion protection. OpenNeko adds
  the `vector` extension.
- One S3 bucket with all public access blocked and TLS only. User files go
  under `files/`, the shared folders under `state/`. The tasks use their
  task roles; there is no bucket key.
- Secrets Manager secrets with generated values: the database login, the
  install secret key, the tick token, the runner secret and the data
  secret.
- An EventBridge rule that calls `POST https://<domain>/internal/tick?wait=false` each
  minute through an API destination. The connection keeps the tick token.
- A role for each part. Web reads only `state/` in the bucket. Data reads
  `files/` and `state/`. The runner has no task role and reads only the
  runner secret.

Logs go to CloudWatch Logs (`/openneko/<prefix>`, 30 days).
`OPENNEKO_INSTALL_KIND` is `aws-marketplace`, so the update notice shows the
AWS update steps.

## Inputs

| Input | Default | What it does |
|-------|---------|--------------|
| `NamePrefix` | `openneko` | The prefix of each resource name. |
| `ImageTag` | `v7.3.2` | The OpenNeko release. |
| `DomainName` | none | The domain for OpenNeko. The load balancer needs it for TLS. |
| `HostedZoneId` | empty | Optional. A Route 53 zone of the domain. |
| `ImageRepository` | `ghcr.io/open-neko` | Advanced. The registry folder with the images. |
| `WebImageDigest`, `ServeImageDigest`, `CliImageDigest` | empty | Advanced. The digest of each image. A digest pins the image. |

The region is the region of the stack. The model provider key is not an
input. The administrator adds it in OpenNeko after the install.

AWS gives a load balancer no certificate for its own name, so a domain is
necessary. With `HostedZoneId`, the stack validates the certificate and adds
the DNS record. Without it, the stack waits until you add the validation
record that ACM shows. Then point the domain at the `LoadBalancerDnsName`
output.

## What it costs

A rough range for one month, from AWS list prices in `us-east-1` when this
page was written. Check the AWS Pricing Calculator for your region.

| Part | Assumption | Per month |
|------|------------|-----------|
| Fargate | 3 tasks, 1 vCPU and 2 GB each, ARM, always on | USD 80 to 110 |
| RDS | db.t4g.medium, 20 GB gp3, backups | USD 55 to 75 |
| Load balancer | Light traffic | USD 18 to 30 |
| NAT gateway | Light traffic | USD 33 to 50 |
| Secrets, logs, bucket, EventBridge | Light use | USD 5 to 20 |
| **Total** | | **USD 190 to 285** |

Model provider calls are billed by the provider.

## Install

Create a stack from `openneko.yaml` in the CloudFormation console, or:

```sh
aws cloudformation deploy --template-file openneko.yaml --stack-name openneko \
  --capabilities CAPABILITY_IAM \
  --parameter-overrides DomainName=<your-domain> HostedZoneId=<zone-id>
```

## First install checklist

- Pin the images. A release tag can move. Get the digest of each image
  with `docker buildx imagetools inspect ghcr.io/open-neko/neko-web:<tag>`
  (and `neko-serve`, `neko-cli`), and give the three digests in `WebImageDigest`, `ServeImageDigest` and `CliImageDigest`.
- The `setup` container of the data task writes the first DeepORG
  configuration into the database from the seed in the serve image. Serve
  starts only after it ends with success. When the data task stops, read
  the log of `setup` first.

## After the install

Until sign-in is on, OpenNeko lets in only a person who has the setup key.

1. Run the command of the `SetupKeyCommand` output. It prints the setup key.
   You can also read the `<NamePrefix>/setup-key` secret in the Secrets
   Manager console.
2. Open the `Url` output. Enter the setup key.
3. Turn on email-link sign-in. Give the sender address, the key of your
   email service (Resend, Postmark or SendGrid) and your own email address.
4. Open the sign-in link that OpenNeko emails you. From now on, the setup
   key gives no access.
5. Finish the setup: connect your data and add the model provider key.

## Update to a new version

Update the stack and set `ImageTag` to the new release. ECS starts new
tasks. Each new task runs `openneko migrate` before web or serve starts.

## Remove

1. Turn off deletion protection on the RDS instance
   (`aws rds modify-db-instance --db-instance-identifier <prefix>-db --no-deletion-protection --apply-immediately`).
2. Delete the stack. CloudFormation keeps a final snapshot of the database.
3. The stack keeps the bucket and the secret key secret. Empty and delete
   the bucket, and delete the secret, when you do not need them.

Keep a copy of the secret key (output `SecretKeyArn`) if you plan to
restore from the snapshot.

## Security notes

- The database and the tasks have no public address.
- The bucket blocks all public access and refuses plain http.
- Containers get secrets as ECS secrets from Secrets Manager.
- Nothing here prints a secret. CloudFormation passes the database password
  and the tick token as dynamic references.

## Confirm against the current marketplace docs before listing

- AWS Marketplace container products can deliver a CloudFormation template
  for ECS. Confirm that this form fits the current "container product"
  delivery options, and whether a customer-deployed product with no charge
  needs a different product type.
- AWS Marketplace requires the images in its own ECR repositories. Set
  `ImageRepository` to that address for the listing.
- Confirm the rules on parameters, on `CAPABILITY_IAM`, and on resources
  that the stack keeps after deletion (bucket and secret key).
