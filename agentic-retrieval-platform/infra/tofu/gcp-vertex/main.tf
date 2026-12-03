# GCP side of the LLM provider expansion: API enablement, a dedicated
# service account with roles/aiplatform.user, and optional Workload
# Identity Federation binding for the cluster. Offline-validated only;
# never applied (no GCP project exists yet - see runbook).

terraform {
  required_version = ">= 1.8"
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = ">= 6.0, < 8.0"
    }
  }
}

provider "google" {
  project = var.project_id
  region  = var.location
}

variable "project_id" {
  type        = string
  description = "GCP project id (billing enabled). Must match VERTEX_PROJECT."
}

variable "location" {
  type    = string
  default = "us-central1"
}

variable "workload_identity_pool_principal" {
  type        = string
  description = "Optional principalSet:// member allowed to impersonate the SA (Workload Identity Federation for the cluster). Empty = SA only; use a short-lived key-less impersonation from a trusted identity."
  default     = ""
}

resource "google_project_service" "aiplatform" {
  service            = "aiplatform.googleapis.com"
  disable_on_destroy = false
}

resource "google_service_account" "caller" {
  account_id   = "agentic-retrieval-vertex"
  display_name = "Agentic Retrieval Platform - Vertex AI caller"
  depends_on   = [google_project_service.aiplatform]
}

resource "google_project_iam_member" "vertex_user" {
  project = var.project_id
  role    = "roles/aiplatform.user"
  member  = "serviceAccount:${google_service_account.caller.email}"
}

resource "google_service_account_iam_member" "wif" {
  count              = var.workload_identity_pool_principal == "" ? 0 : 1
  service_account_id = google_service_account.caller.name
  role               = "roles/iam.workloadIdentityUser"
  member             = var.workload_identity_pool_principal
}

output "service_account_email" {
  value = google_service_account.caller.email
}
