output "url" {
  description = "The address of OpenNeko. Open it and enter the setup key to start the first setup."
  value       = local.public_url
}

output "run_url" {
  description = "The run.app address of the web service."
  value       = local.run_url
}

output "domain_records" {
  description = "The DNS records for your own domain. Empty without a domain."
  value       = var.domain != "" ? google_cloud_run_domain_mapping.web[0].status[0].resource_records : []
}

output "database_instance" {
  description = "The Cloud SQL instance."
  value       = google_sql_database_instance.this.name
}

output "bucket" {
  description = "The Cloud Storage bucket for user files and shared folders."
  value       = google_storage_bucket.data.name
}

output "secret_key_secret" {
  description = "The Secret Manager secret that holds the install's secret key. Keep a copy in a safe place."
  value       = google_secret_manager_secret.this["secret-key"].secret_id
}

output "setup_key_command" {
  description = "The command that prints the setup key. Only the first setup needs it; it stops working when sign-in is on."
  value       = "gcloud secrets versions access latest --secret=${google_secret_manager_secret.this["setup-key"].secret_id} --project=${var.project_id}"
}
