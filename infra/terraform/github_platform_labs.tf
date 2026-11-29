# The GitOps repo itself, codified as it exists live (verified via the
# GitHub API on 2026-11-28 and imported into local state).
#
# Import:
#   tofu import github_repository.platform_labs platform-labs
#   tofu import github_branch_default.platform_labs platform-labs

resource "github_repository" "platform_labs" {
  name        = "platform-labs"
  description = "Platform engineering lab: GitOps-delivered proof-of-concept services on k3s — an agent platform with hybrid retrieval and an eval harness, progressive delivery, and observability."
  visibility  = "public"

  topics = [
    "argocd",
    "gitops",
    "k3s",
    "langgraph",
    "platform-engineering",
    "progressive-delivery",
  ]

  has_issues   = true
  has_projects = true
  has_wiki     = false

  allow_merge_commit     = true
  allow_squash_merge     = true
  allow_rebase_merge     = true
  delete_branch_on_merge = false

  archived = false
}

resource "github_branch_default" "platform_labs" {
  repository = github_repository.platform_labs.name
  branch     = "main"
}
