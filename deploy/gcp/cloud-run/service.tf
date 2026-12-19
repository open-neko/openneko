locals {
  db_env = {
    NEKO_PG_HOST     = google_sql_database_instance.this.private_ip_address
    NEKO_PG_PORT     = "5432"
    NEKO_PG_USER     = google_sql_user.neko.name
    NEKO_PG_DATABASE = google_sql_database.neko.name
    NEKO_PG_SSLMODE  = "require"
  }
  db_secrets = {
    NEKO_PG_PASSWORD    = "db-password"
    OPENNEKO_SECRET_KEY = "secret-key"
  }
  state_env = {
    OPENNEKO_STATE_STORE           = "shared"
    OPENNEKO_STATE_BUCKET          = local.state_bucket
    OPENNEKO_STATE_BUCKET_ENDPOINT = local.gcs_endpoint
    OPENNEKO_STATE_BUCKET_REGION   = "auto"
  }
  state_secrets = {
    OPENNEKO_STATE_BUCKET_KEY_ID = "bucket-key-id"
    OPENNEKO_STATE_BUCKET_SECRET = "bucket-key-secret"
  }

  web_env = merge(local.db_env, local.state_env, {
    OPENNEKO_INSTALL_KIND         = "gcp-marketplace"
    OPENNEKO_SCHEDULER            = "external"
    OPENNEKO_WEB_JOBS             = "true"
    OPENNEKO_PUBLIC_URL           = local.public_url
    OPENNEKO_SERVE_URL            = "http://127.0.0.1:8090"
    OPENNEKO_BUILTIN_GRAPHJIN_URL = "http://127.0.0.1:8081"
    OPENNEKO_GRAPHJIN_CONFIG      = local.graphjin
    OPENNEKO_KEY_DOOR_SOCKET      = local.door_socket
    OPENNEKO_TICK_OIDC_AUDIENCE   = local.tick_url
    OPENNEKO_TICK_OIDC_EMAIL      = google_service_account.tick.email
    }, var.runner_service ? {
    OPENNEKO_RUNNER_URL = local.runner_url
    } : {
    OPENNEKO_SERVE_SOCKET   = local.serve_socket
    OPENNEKO_AGENT_RUNS_DIR = local.agent_runs
  })
  web_secrets = merge(local.db_secrets, local.state_secrets, {
    OPENNEKO_JOBS_WAKE_TOKEN = "tick-token"
    OPENNEKO_SETUP_KEY       = "setup-key"
  }, var.runner_service ? { OPENNEKO_RUNNER_SECRET = "runner-secret" } : {})

  serve_env = merge({
    OPENNEKO_SERVE_CREDENTIALS     = "/credentials"
    OPENNEKO_SERVE_ADDR            = "127.0.0.1:8090"
    OPENNEKO_GRAPHJIN_CONFIG       = local.graphjin
    OPENNEKO_GRAPHJIN_ADDR         = "127.0.0.1:8081"
    OPENNEKO_KEY_DOOR_SOCKET       = local.door_socket
    OPENNEKO_FILES_BUCKET          = local.files_bucket
    OPENNEKO_FILES_BUCKET_ENDPOINT = local.gcs_endpoint
    OPENNEKO_FILES_BUCKET_REGION   = "auto"
    OPENNEKO_SANDBOX_URL           = ""
    }, var.runner_service ? {} : {
    OPENNEKO_SERVE_SOCKET   = local.serve_socket
    OPENNEKO_AGENT_RUNS_DIR = local.agent_runs
  })
  serve_secrets = {
    OPENNEKO_FILES_BUCKET_KEY_ID = "bucket-key-id"
    OPENNEKO_FILES_BUCKET_SECRET = "bucket-key-secret"
  }

  setup_env     = merge(local.db_env, local.state_env, { XDG_CONFIG_HOME = "/config", OPENNEKO_GRAPHJIN_CONFIG = local.graphjin })
  setup_secrets = merge(local.db_secrets, local.state_secrets)

  run_token = lower(replace(var.image_tag, ".", "-"))
  egress    = var.runner_service ? "ALL_TRAFFIC" : "PRIVATE_RANGES_ONLY"
}

resource "google_cloud_run_v2_job" "migrate" {
  name                = "${var.name_prefix}-migrate"
  location            = var.region
  deletion_protection = false
  run_execution_token = "migrate-${local.run_token}"

  template {
    task_count = 1
    template {
      service_account = google_service_account.setup.email
      timeout         = "1800s"
      max_retries     = 1

      vpc_access {
        egress = "PRIVATE_RANGES_ONLY"
        network_interfaces {
          network    = google_compute_network.this.id
          subnetwork = google_compute_subnetwork.run.id
        }
      }

      containers {
        image = local.images.cli
        args  = ["migrate"]

        resources {
          limits = { cpu = "1", memory = "1Gi" }
        }

        dynamic "env" {
          for_each = local.db_env
          content {
            name  = env.key
            value = env.value
          }
        }
        dynamic "env" {
          for_each = local.db_secrets
          content {
            name = env.key
            value_source {
              secret_key_ref {
                secret  = google_secret_manager_secret.this[env.value].secret_id
                version = "latest"
              }
            }
          }
        }
      }
    }
  }

  depends_on = [
    google_secret_manager_secret_iam_member.this,
    google_secret_manager_secret_version.this,
    google_sql_database.neko,
    google_sql_user.neko,
  ]
}

resource "google_cloud_run_v2_job" "setup" {
  name                = "${var.name_prefix}-setup"
  location            = var.region
  deletion_protection = false
  run_execution_token = "setup-${local.run_token}"

  template {
    task_count = 1
    template {
      service_account = google_service_account.setup.email
      timeout         = "900s"
      max_retries     = 1

      vpc_access {
        egress = "PRIVATE_RANGES_ONLY"
        network_interfaces {
          network    = google_compute_network.this.id
          subnetwork = google_compute_subnetwork.run.id
        }
      }

      containers {
        image = local.images.serve
        args  = ["serve-init"]

        resources {
          limits = { cpu = "1", memory = "1Gi" }
        }

        dynamic "env" {
          for_each = local.setup_env
          content {
            name  = env.key
            value = env.value
          }
        }
        dynamic "env" {
          for_each = local.setup_secrets
          content {
            name = env.key
            value_source {
              secret_key_ref {
                secret  = google_secret_manager_secret.this[env.value].secret_id
                version = "latest"
              }
            }
          }
        }
      }
    }
  }

  depends_on = [google_cloud_run_v2_job.migrate]
}

resource "google_cloud_run_v2_service" "web" {
  name                 = local.service_name
  location             = var.region
  ingress              = "INGRESS_TRAFFIC_ALL"
  invoker_iam_disabled = true
  deletion_protection  = var.deletion_protection

  scaling {
    min_instance_count = 1
    max_instance_count = 1
  }

  template {
    service_account                  = google_service_account.web.email
    execution_environment            = "EXECUTION_ENVIRONMENT_GEN2"
    timeout                          = "3600s"
    max_instance_request_concurrency = 80

    scaling {
      min_instance_count = 1
      max_instance_count = 1
    }

    vpc_access {
      egress = local.egress
      network_interfaces {
        network    = google_compute_network.this.id
        subnetwork = google_compute_subnetwork.run.id
      }
    }

    volumes {
      name = "run"
      empty_dir {
        medium     = "MEMORY"
        size_limit = "64Mi"
      }
    }
    volumes {
      name = "door"
      empty_dir {
        medium     = "MEMORY"
        size_limit = "1Mi"
      }
    }
    volumes {
      name = "agent-runs"
      empty_dir {
        medium     = "MEMORY"
        size_limit = "1Gi"
      }
    }
    volumes {
      name = "graphjin"
      empty_dir {
        medium     = "MEMORY"
        size_limit = "256Mi"
      }
    }
    volumes {
      name = "credentials"
      empty_dir {
        medium     = "MEMORY"
        size_limit = "1Mi"
      }
    }

    containers {
      name       = "web"
      image      = local.images.web
      depends_on = ["serve-keys"]

      ports {
        name           = "http1"
        container_port = 8080
      }

      resources {
        limits            = { cpu = "1", memory = "2Gi" }
        cpu_idle          = false
        startup_cpu_boost = true
      }

      startup_probe {
        period_seconds    = 5
        timeout_seconds   = 3
        failure_threshold = 60
        http_get {
          path = "/readyz"
          port = 8080
        }
      }

      readiness_probe {
        period_seconds    = 10
        timeout_seconds   = 3
        failure_threshold = 3
        http_get {
          path = "/readyz"
          port = 8080
        }
      }

      volume_mounts {
        name       = "run"
        mount_path = "/run/openneko"
      }
      volume_mounts {
        name       = "door"
        mount_path = "/run/openneko-door"
      }
      volume_mounts {
        name       = "agent-runs"
        mount_path = local.agent_runs
      }
      volume_mounts {
        name       = "graphjin"
        mount_path = "/config/graphjin"
      }

      dynamic "env" {
        for_each = local.web_env
        content {
          name  = env.key
          value = env.value
        }
      }
      dynamic "env" {
        for_each = local.web_secrets
        content {
          name = env.key
          value_source {
            secret_key_ref {
              secret  = google_secret_manager_secret.this[env.value].secret_id
              version = "latest"
            }
          }
        }
      }
    }

    containers {
      name  = "serve-keys"
      image = local.images.serve
      args  = ["serve-init", "--dir", "/credentials", "--hold"]

      resources {
        limits = { cpu = "1", memory = "512Mi" }
      }

      volume_mounts {
        name       = "credentials"
        mount_path = "/credentials"
      }

      dynamic "env" {
        for_each = local.setup_env
        content {
          name  = env.key
          value = env.value
        }
      }
      dynamic "env" {
        for_each = local.setup_secrets
        content {
          name = env.key
          value_source {
            secret_key_ref {
              secret  = google_secret_manager_secret.this[env.value].secret_id
              version = "latest"
            }
          }
        }
      }
    }

    containers {
      name       = "serve"
      image      = local.images.serve
      args       = ["serve"]
      depends_on = ["web"]

      resources {
        limits = { cpu = "1", memory = "2Gi" }
      }

      volume_mounts {
        name       = "run"
        mount_path = "/run/openneko"
      }
      volume_mounts {
        name       = "door"
        mount_path = "/run/openneko-door"
      }
      volume_mounts {
        name       = "agent-runs"
        mount_path = local.agent_runs
      }
      volume_mounts {
        name       = "graphjin"
        mount_path = "/config/graphjin"
      }
      volume_mounts {
        name       = "credentials"
        mount_path = "/credentials"
      }

      dynamic "env" {
        for_each = local.serve_env
        content {
          name  = env.key
          value = env.value
        }
      }
      dynamic "env" {
        for_each = local.serve_secrets
        content {
          name = env.key
          value_source {
            secret_key_ref {
              secret  = google_secret_manager_secret.this[env.value].secret_id
              version = "latest"
            }
          }
        }
      }
    }
  }

  depends_on = [
    google_cloud_run_v2_job.setup,
    google_secret_manager_secret_iam_member.this,
    google_storage_bucket_iam_member.bucket,
  ]
}

resource "google_cloud_run_v2_service" "runner" {
  count                = var.runner_service ? 1 : 0
  name                 = "${var.name_prefix}-runner"
  location             = var.region
  ingress              = "INGRESS_TRAFFIC_INTERNAL_ONLY"
  invoker_iam_disabled = true
  deletion_protection  = var.deletion_protection

  template {
    service_account                  = google_service_account.runner.email
    execution_environment            = "EXECUTION_ENVIRONMENT_GEN2"
    timeout                          = "3600s"
    max_instance_request_concurrency = 32

    scaling {
      min_instance_count = 1
      max_instance_count = 3
    }

    volumes {
      name = "agent-runs"
      empty_dir {
        medium     = "MEMORY"
        size_limit = "1Gi"
      }
    }

    containers {
      name  = "runner"
      image = local.images.serve
      args  = ["runner"]

      ports {
        name           = "http1"
        container_port = 8095
      }

      resources {
        limits   = { cpu = "1", memory = "2Gi" }
        cpu_idle = false
      }

      startup_probe {
        period_seconds    = 5
        failure_threshold = 24
        tcp_socket {
          port = 8095
        }
      }

      volume_mounts {
        name       = "agent-runs"
        mount_path = local.agent_runs
      }

      env {
        name  = "OPENNEKO_AGENT_RUNS_DIR"
        value = local.agent_runs
      }
      env {
        name  = "OPENNEKO_SANDBOX_URL"
        value = ""
      }
      env {
        name = "OPENNEKO_RUNNER_SECRET"
        value_source {
          secret_key_ref {
            secret  = google_secret_manager_secret.this["runner-secret"].secret_id
            version = "latest"
          }
        }
      }
    }
  }

  depends_on = [google_secret_manager_secret_iam_member.this]
}

resource "google_cloud_run_domain_mapping" "web" {
  count    = var.domain != "" ? 1 : 0
  name     = var.domain
  location = var.region

  metadata {
    namespace = var.project_id
  }

  spec {
    route_name = google_cloud_run_v2_service.web.name
  }
}

resource "google_cloud_scheduler_job" "tick" {
  name             = "${var.name_prefix}-tick"
  region           = var.region
  description      = "Calls the OpenNeko tick each minute."
  schedule         = "* * * * *"
  time_zone        = "Etc/UTC"
  attempt_deadline = "1800s"

  retry_config {
    retry_count = 0
  }

  http_target {
    http_method = "POST"
    uri         = "${local.tick_url}?max_seconds=${var.tick_max_seconds}"

    oidc_token {
      service_account_email = google_service_account.tick.email
      audience              = local.tick_url
    }
  }

  depends_on = [google_cloud_run_v2_service.web]
}
