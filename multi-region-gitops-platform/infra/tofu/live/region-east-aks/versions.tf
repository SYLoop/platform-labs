terraform {
  required_version = ">= 1.8"

  required_providers {
    azurerm = {
      source  = "hashicorp/azurerm"
      version = "~> 4.50"
    }
  }

  # Remote state in Azure Blob Storage with blob-lease locking and
  # Entra ID auth (no storage keys). Values come from a partial backend
  # config kept out of git:  tofu init -backend-config=backend.hcl
  # (see backend.hcl.example).
  backend "azurerm" {}
}

provider "azurerm" {
  features {}
  subscription_id     = var.subscription_id
  storage_use_azuread = true
}
