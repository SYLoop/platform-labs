# Provider requirements for the AWS agent lab. OpenTofu
# (`tofu init` / `tofu plan`); kept Terraform-compatible syntax like
# the rest of the repo's IaC.
terraform {
  required_version = ">= 1.6"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.0"
    }
    # awscc (Cloud Control API) intentionally absent: no service in
    # the current design needs Cloud Control coverage beyond the aws
    # provider (Bedrock/AgentCore are out of scope entirely — see
    # modules/ai). Add it only when a concrete resource proves the
    # gap — see "Open questions" in
    # docs/aws-agent-lab-architecture.md.
    #
    # kubernetes / helm providers intentionally absent: in-cluster
    # workloads are Argo CD's job (GitOps), same split as the rest of
    # this repo. OpenTofu stops at the cluster boundary; Karpenter is
    # installed as a cluster add-on workload, not from here, unless a
    # drill explicitly decides otherwise (TODO in modules/compute).
  }

  # Backend intentionally NOT configured here. After running
  # scripts/bootstrap-state.sh, copy backend.tf.example to
  # backend.tf (gitignored) and fill in the bucket/table it created.
}
