variable "project_id" {
  description = "The Google Cloud project that holds OpenNeko."
  type        = string
}

variable "region" {
  description = "The region of all resources."
  type        = string
  default     = "us-central1"
}

variable "name_prefix" {
  description = "The prefix of each resource name."
  type        = string
  default     = "openneko"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,16}[a-z0-9]$", var.name_prefix))
    error_message = "Use 3 to 18 lower-case letters, digits or hyphens. Start with a letter."
  }
}

variable "image_digests" {
  description = "Optional. The sha256 digest of each image: web, serve and cli. A digest pins the image, so a moved tag does not change it."
  type        = map(string)
  default     = {}

  validation {
    condition     = alltrue([for k, v in var.image_digests : contains(["web", "serve", "cli"], k) && can(regex("^sha256:[0-9a-f]{64}$", v))])
    error_message = "Use the keys web, serve and cli, each with a value sha256:<64 hex digits>."
  }
}

variable "image_tag" {
  description = "The OpenNeko release to run."
  type        = string
  default     = "v7.3.2"

  validation {
    condition     = can(regex("^v[0-9]+\\.[0-9]+\\.[0-9]+(-[0-9A-Za-z.-]+)?$", var.image_tag))
    error_message = "Use a release tag, for example v7.3.2."
  }
}

variable "domain" {
  description = "Optional. Your own domain for OpenNeko, for example ai.example.com. Empty uses the run.app address."
  type        = string
  default     = ""
}

variable "image_registry" {
  description = "Optional. The registry folder that holds the OpenNeko images. Empty makes an Artifact Registry copy of ghcr.io/open-neko."
  type        = string
  default     = ""
}

variable "runner_service" {
  description = "Run the agent turns in a Cloud Run service of their own. Web stays at one copy."
  type        = bool
  default     = false
}

variable "deletion_protection" {
  description = "Protect the database and the Cloud Run service from deletion. Set false before you remove OpenNeko."
  type        = bool
  default     = true
}

variable "tick_max_seconds" {
  description = "The most seconds that one scheduler call works the queue. Cloud Scheduler stops an HTTP call at 1800 seconds."
  type        = number
  default     = 1740

  validation {
    condition     = var.tick_max_seconds >= 60 && var.tick_max_seconds <= 1740
    error_message = "Use 60 to 1740 seconds: Cloud Scheduler stops an HTTP call at 1800 seconds."
  }
}
