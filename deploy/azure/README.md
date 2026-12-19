# OpenNeko on Azure Container Apps

This Bicep template installs OpenNeko in your own Azure subscription. It
follows [SERVERLESS.md](../../SERVERLESS.md).

| File | What it is |
|------|------------|
| `main.bicep`, `modules/` | The source. |
| `mainTemplate.json` | The ARM template, built from `main.bicep`. |
| `createUiDefinition.json` | The install form of the Azure portal. |

After a change to `main.bicep`, build `mainTemplate.json` again:

```sh
bicep build main.bicep --outfile mainTemplate.json
```

## What it creates

- A Container Apps environment in its own virtual network, with logs to a
  Log Analytics workspace (30 days).
- Two container apps in that environment:
  - `web` (`openneko web`) with external https ingress on 8080. Startup and
    readiness probe `GET /readyz`.
  - `data` (`openneko serve` with DeepORG) with internal TCP ingress on 8090
    and 8081. Max 1 replica.
- The `runner` app (`openneko runner`) in a second, internal environment
  in a subnet of its own, with TCP ingress on 8095. The environment is
  internal, so only the virtual network reaches it. Web reaches it
  at `http://<prefix>-runner.<runner environment domain>:8095` through a
  private DNS zone. The network rules of that subnet let in only web on
  port 8095. They stop the runner from reaching the rest of the network,
  ports 5432, 8081 and 8090, Azure Storage and Key Vault. The runner has no
  managed identity; it gets its one secret from the deployment.
- Init containers: `openneko migrate` in web and data, then
  `openneko serve-init` in data. A database lock lets one replica at a time
  run the migration.
- A Container Apps job that calls `POST /internal/tick` each minute with
  the tick token.
- Azure Database for PostgreSQL flexible server 16 with private access only,
  the `vector` extension allowed, 7 days of backups and a delete lock.
- A storage account with a private container `openneko`. Public blob access
  is off. Only the Container Apps subnet reaches it. User files go under
  `files/`, the shared folders under `state/` (`az://`).
- A Key Vault with RBAC. A deployment script makes the secrets once: the
  database password, the install secret key, the tick token, the runner
  secret and the data secret. A second deployment keeps them.
- A managed identity for web, data, the tick job and the setup script. Each
  reads only its own secrets.

`OPENNEKO_INSTALL_KIND` is `azure-marketplace`, so the update notice shows
the Azure update steps.

## Inputs

| Input | Default | What it does |
|-------|---------|--------------|
| `location` | the resource group region | The region of all resources. |
| `namePrefix` | `openneko` | The prefix of each resource name. |
| `imageTag` | `v7.3.2` | The OpenNeko release. |
| `customDomain` | empty | Optional. Your own domain, after you bind it. |
| `imageRepository` | `ghcr.io/open-neko` | Advanced. The registry folder with the images. |
| `imageDigests` | empty | Advanced. The digest of each image (`web`, `serve`, `cli`). A digest pins the image. |

The model provider key is not an input. The administrator adds it in
OpenNeko after the install.

## What it costs

A rough range for one month, from Azure list prices in East US when this
page was written. Check the Azure pricing calculator for your region.

| Part | Assumption | Per month |
|------|------------|-----------|
| Container Apps | 3 apps, 1 vCPU and 2 GiB each, always on | USD 150 to 220 |
| Tick job | 1 run each minute, a few seconds each | USD 5 to 15 |
| PostgreSQL | Burstable B2s, 32 GB | USD 50 to 70 |
| Storage, Key Vault, logs | Light use | USD 5 to 25 |
| **Total** | | **USD 210 to 330** |

Model provider calls are billed by the provider.

## Install

Use the Azure portal form, or:

```sh
az group create --name openneko --location eastus
az deployment group create --resource-group openneko --template-file main.bicep
```

## First install checklist

- Pin the images. A release tag can move. Get the digest of each image
  with `docker buildx imagetools inspect ghcr.io/open-neko/neko-web:<tag>`
  (and `neko-serve`, `neko-cli`), and give the three digests in `imageDigests`.
- Key Vault roles can take some minutes to reach Key Vault. When the first
  deployment stops with a Key Vault secret error in web, data or the tick
  job, run the same deployment again. The runner gets its secret from the
  deployment and does not wait for a role.
- Web reaches the runner by its full name through a private DNS zone. Web
  reaches the data app by its short name `http://<prefix>-data:8090` with
  TCP ingress. After the first deployment, open the diagnosis report in
  the settings and confirm that the data service answers.

## After the install

Until sign-in is on, OpenNeko lets in only a person who has the setup key.

1. Run the command of the `setupKeyCommand` output. It prints the setup key
   from the key vault. You can also read the `setup-key` secret in the
   Azure portal.
2. Open the `url` output. Enter the setup key.
3. Turn on email-link sign-in. Give the sender address, the key of your
   email service (Resend, Postmark or SendGrid) and your own email address.
4. Open the sign-in link that OpenNeko emails you. From now on, the setup
   key gives no access.
5. Finish the setup: connect your data and add the model provider key.

For your own domain:

1. Add a CNAME record from the domain to the `appUrl` host, and a TXT
   record `asuid.<domain>` with the `customDomainVerificationId` output.
2. Run `az containerapp hostname add` and
   `az containerapp hostname bind --validation-method CNAME` for the web app.
3. Deploy the template again with `customDomain` set.

## Update to a new version

Deploy the template again with `imageTag` set to the new release. The
secrets stay. Each new replica runs `openneko migrate` before it starts.

## Remove

1. Remove the delete lock `openneko-database` from the PostgreSQL server.
2. Delete the resource group.
3. Key Vault keeps deleted secrets for 7 days. Purge the vault if you need
   the name again sooner.

Keep a copy of the `secret-key` secret if you plan to restore the database.

## Security notes

- The database has no public address. The storage account refuses public
  access and accepts only the Container Apps subnet.
- The public address uses TLS from Container Apps.
- Container apps read secrets from Key Vault through their identities. No
  secret is a clear value in the template or in an output.

## Confirm against the current marketplace docs before listing

- This folder has the files of an Azure Application solution template:
  `mainTemplate.json` and `createUiDefinition.json`. Confirm the current
  rules for the package, and run the ARM template test toolkit (`arm-ttk`)
  on it.
- The marketplace asks for a customer usage attribution (`pid-...`)
  deployment in the template. Add it with the id of the listing.
- Confirm that the marketplace accepts a deployment script, and that the
  customer's subscription policy allows the storage account that the
  script makes for itself.
- The images come from `ghcr.io/open-neko`. Confirm whether the listing
  must host them in an Azure registry.
