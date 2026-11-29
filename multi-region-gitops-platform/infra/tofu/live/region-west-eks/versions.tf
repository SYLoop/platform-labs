terraform {
  required_version = ">= 1.8"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 6.59, < 7.0"
    }
  }

  # Remote state in S3 with native S3 lockfiles (no DynamoDB table).
  # Values come from a partial backend config kept out of git:
  #   tofu init -backend-config=backend.hcl   (see backend.hcl.example)
  backend "s3" {}
}

provider "aws" {
  region = var.region

  default_tags {
    tags = {
      project     = "multi-region-gitops-platform"
      environment = "production"
    }
  }
}
