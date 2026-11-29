variable "environment" {
  type        = string
  description = "Environment label for names/tags."
}

variable "provider_key_parameters" {
  type        = map(string)
  description = "Map of provider name -> SSM Parameter Store SecureString parameter NAME holding that provider's API key. Names only: keys are created and rotated out of band, and their values never appear in code, variables, or state. Expected providers: opencode_go (primary), agy_pool, cursor."
  default     = {}
}

variable "provider_base_urls" {
  type        = map(string)
  description = "Map of provider name -> API base URL the workers call (e.g. the OpenCode Go endpoint). Routing data only; the endpoints are on the public internet, reached via public-subnet egress (no NAT — see modules/network)."
  default     = {}
}

variable "provider_routes" {
  type        = map(string)
  description = "Map of job class -> provider name, encoding the agreed split: agent turns and evals go to OpenCode Go; coding work goes to agy-pool (cursor is the alternate coding backend, selected per job). Values must be keys of var.provider_key_parameters."
  default = {
    agent_turns = "opencode_go"
    evals       = "opencode_go"
    coding      = "agy_pool"
  }
}
