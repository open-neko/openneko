data "google_project" "this" {}

locals {
  apis = [
    "artifactregistry.googleapis.com",
    "cloudscheduler.googleapis.com",
    "compute.googleapis.com",
    "iam.googleapis.com",
    "run.googleapis.com",
    "secretmanager.googleapis.com",
    "servicenetworking.googleapis.com",
    "sqladmin.googleapis.com",
  ]

  registry = var.image_registry != "" ? trimsuffix(var.image_registry, "/") : "${var.region}-docker.pkg.dev/${var.project_id}/${google_artifact_registry_repository.ghcr[0].repository_id}/open-neko"
  images = {
    for role in ["web", "serve", "cli"] : role => (
      contains(keys(var.image_digests), role)
      ? "${local.registry}/neko-${role}@${var.image_digests[role]}"
      : "${local.registry}/neko-${role}:${var.image_tag}"
    )
  }

  service_name = "${var.name_prefix}-web"
  run_url      = "https://${local.service_name}-${data.google_project.this.number}.${var.region}.run.app"
  public_url   = var.domain != "" ? "https://${var.domain}" : local.run_url
  tick_url     = "${local.run_url}/internal/tick"
  runner_url   = "https://${var.name_prefix}-runner-${data.google_project.this.number}.${var.region}.run.app"

  state_bucket = "s3://${google_storage_bucket.data.name}/state"
  files_bucket = "s3://${google_storage_bucket.data.name}/files"
  gcs_endpoint = "https://storage.googleapis.com"
  graphjin     = "/config/graphjin/agentic.yml"
  agent_runs   = "/var/lib/openneko/agent-runs"
  serve_socket = "/run/openneko/serve.sock"
  door_socket  = "/run/openneko-door/keydoor.sock"
}

resource "google_project_service" "api" {
  for_each           = toset(local.apis)
  service            = each.value
  disable_on_destroy = false
}

resource "google_artifact_registry_repository" "ghcr" {
  count         = var.image_registry == "" ? 1 : 0
  location      = var.region
  repository_id = "${var.name_prefix}-images"
  description   = "A copy of the OpenNeko images from ghcr.io."
  format        = "DOCKER"
  mode          = "REMOTE_REPOSITORY"

  remote_repository_config {
    description = "ghcr.io"
    docker_repository {
      custom_repository {
        uri = "https://ghcr.io"
      }
    }
  }

  depends_on = [google_project_service.api]
}

resource "google_compute_network" "this" {
  name                    = "${var.name_prefix}-net"
  auto_create_subnetworks = false
  depends_on              = [google_project_service.api]
}

resource "google_compute_subnetwork" "run" {
  name                     = "${var.name_prefix}-run"
  network                  = google_compute_network.this.id
  region                   = var.region
  ip_cidr_range            = "10.10.0.0/24"
  private_ip_google_access = true
}

resource "google_compute_global_address" "sql" {
  name          = "${var.name_prefix}-sql-range"
  purpose       = "VPC_PEERING"
  address_type  = "INTERNAL"
  prefix_length = 20
  network       = google_compute_network.this.id
}

resource "google_service_networking_connection" "sql" {
  network                 = google_compute_network.this.id
  service                 = "servicenetworking.googleapis.com"
  reserved_peering_ranges = [google_compute_global_address.sql.name]
}

resource "google_compute_router" "nat" {
  count   = var.runner_service ? 1 : 0
  name    = "${var.name_prefix}-router"
  network = google_compute_network.this.id
  region  = var.region
}

resource "google_compute_router_nat" "nat" {
  count                              = var.runner_service ? 1 : 0
  name                               = "${var.name_prefix}-nat"
  router                             = google_compute_router.nat[0].name
  region                             = var.region
  nat_ip_allocate_option             = "AUTO_ONLY"
  source_subnetwork_ip_ranges_to_nat = "ALL_SUBNETWORKS_ALL_IP_RANGES"

  log_config {
    enable = true
    filter = "ERRORS_ONLY"
  }
}

resource "random_id" "suffix" {
  byte_length = 3
}

resource "google_sql_database_instance" "this" {
  name                = "${var.name_prefix}-db-${random_id.suffix.hex}"
  database_version    = "POSTGRES_16"
  region              = var.region
  deletion_protection = var.deletion_protection

  settings {
    tier                        = "db-custom-1-3840"
    edition                     = "ENTERPRISE"
    availability_type           = "ZONAL"
    disk_type                   = "PD_SSD"
    disk_size                   = 10
    disk_autoresize             = true
    deletion_protection_enabled = var.deletion_protection

    ip_configuration {
      ipv4_enabled    = false
      private_network = google_compute_network.this.id
      ssl_mode        = "ENCRYPTED_ONLY"
    }

    backup_configuration {
      enabled                        = true
      point_in_time_recovery_enabled = true
      start_time                     = "03:00"
    }

    maintenance_window {
      day  = 7
      hour = 4
    }

    insights_config {
      query_insights_enabled = true
    }
  }

  depends_on = [google_service_networking_connection.sql]
}

resource "google_sql_database" "neko" {
  name     = "neko"
  instance = google_sql_database_instance.this.name
}

resource "random_password" "db" {
  length  = 32
  special = false
}

resource "google_sql_user" "neko" {
  name     = "neko"
  instance = google_sql_database_instance.this.name
  password = random_password.db.result
}

resource "google_storage_bucket" "data" {
  name                        = "${var.project_id}-${var.name_prefix}-data"
  location                    = var.region
  uniform_bucket_level_access = true
  public_access_prevention    = "enforced"
  force_destroy               = false

  lifecycle_rule {
    condition {
      age = 1
    }
    action {
      type = "AbortIncompleteMultipartUpload"
    }
  }

  depends_on = [google_project_service.api]
}

resource "google_service_account" "web" {
  account_id   = "${var.name_prefix}-web"
  display_name = "OpenNeko web and serve"
  depends_on   = [google_project_service.api]
}

resource "google_service_account" "runner" {
  account_id   = "${var.name_prefix}-runner"
  display_name = "OpenNeko agent runner"
  depends_on   = [google_project_service.api]
}

resource "google_service_account" "tick" {
  account_id   = "${var.name_prefix}-tick"
  display_name = "OpenNeko tick caller"
  depends_on   = [google_project_service.api]
}

resource "google_service_account" "setup" {
  account_id   = "${var.name_prefix}-setup"
  display_name = "OpenNeko setup jobs"
  depends_on   = [google_project_service.api]
}

resource "google_service_account" "bucket" {
  account_id   = "${var.name_prefix}-bucket"
  display_name = "OpenNeko bucket key"
  depends_on   = [google_project_service.api]
}

resource "google_storage_bucket_iam_member" "bucket" {
  bucket = google_storage_bucket.data.name
  role   = "roles/storage.objectUser"
  member = google_service_account.bucket.member
}

resource "google_storage_hmac_key" "bucket" {
  service_account_email = google_service_account.bucket.email
}

resource "random_password" "secret_key" {
  length  = 48
  special = false
}

resource "random_password" "tick_token" {
  length  = 48
  special = false
}

resource "random_password" "setup_key" {
  length  = 48
  special = false
}

resource "random_password" "runner_secret" {
  length  = 48
  special = false
}

locals {
  secret_names = ["db-password", "secret-key", "tick-token", "setup-key", "runner-secret", "bucket-key-id", "bucket-key-secret"]
  secret_values = {
    "db-password"       = random_password.db.result
    "secret-key"        = random_password.secret_key.result
    "tick-token"        = random_password.tick_token.result
    "setup-key"         = random_password.setup_key.result
    "runner-secret"     = random_password.runner_secret.result
    "bucket-key-id"     = google_storage_hmac_key.bucket.access_id
    "bucket-key-secret" = google_storage_hmac_key.bucket.secret
  }
  secret_readers = {
    "db-password"       = ["web", "setup"]
    "secret-key"        = ["web", "setup"]
    "tick-token"        = ["web"]
    "setup-key"         = ["web"]
    "runner-secret"     = ["web", "runner"]
    "bucket-key-id"     = ["web", "setup"]
    "bucket-key-secret" = ["web", "setup"]
  }
  accounts = {
    web    = google_service_account.web.member
    runner = google_service_account.runner.member
    setup  = google_service_account.setup.member
  }
  secret_access = merge([
    for name in local.secret_names : {
      for role in local.secret_readers[name] : "${name} ${role}" => { secret = name, role = role }
    }
  ]...)
}

resource "google_secret_manager_secret" "this" {
  for_each  = toset(local.secret_names)
  secret_id = "${var.name_prefix}-${each.key}"

  replication {
    auto {}
  }

  depends_on = [google_project_service.api]
}

resource "google_secret_manager_secret_version" "this" {
  for_each    = toset(local.secret_names)
  secret      = google_secret_manager_secret.this[each.key].id
  secret_data = local.secret_values[each.key]
}

resource "google_secret_manager_secret_iam_member" "this" {
  for_each  = local.secret_access
  secret_id = google_secret_manager_secret.this[each.value.secret].id
  role      = "roles/secretmanager.secretAccessor"
  member    = local.accounts[each.value.role]
}
