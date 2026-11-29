variable "region" {
  type        = string
  description = "AWS region (used for AZ selection)."
}

variable "environment" {
  type        = string
  description = "Environment label for names/tags."
}

variable "vpc_cidr" {
  type        = string
  description = "CIDR block for the lab VPC."
  default     = "10.42.0.0/16"
}

variable "enable_vpc_endpoints" {
  type        = bool
  description = "Create VPC endpoints for private-subnet drills. Gateway endpoints (S3, DynamoDB) are FREE and are the preferred kind; interface endpoints bill hourly per AZ, so they are created only when a drill actually needs one (ECR api/dkr, STS, Logs). Default false: public subnets + IGW need no endpoints and no NAT."
  default     = false
}

variable "single_az" {
  type        = bool
  description = "Bias subnets to a single AZ for drills: cross-AZ traffic bills per-GB and drills do not need AZ redundancy. Baseline stacks set false."
  default     = true
}
