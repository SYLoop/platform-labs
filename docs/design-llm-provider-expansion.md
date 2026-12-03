# Design — LLM Provider Expansion (Bedrock + Vertex AI)

Status: design handed to grokbot 2026-12-03. Build order 4 of 4 (smallest).
Repo home: platform-labs, inside `agentic-retrieval-platform/`.

## Why

Gap source: Softchoice 343009 ideal-gaps (2026-11-30). The candidate's production LLM work is Azure AI Foundry + Azure OpenAI (plus OpenRouter in side projects). Amazon Bedrock and Google Vertex AI have never been used. The Agentic Retrieval Platform already abstracts its LLM calls, so this is an extension, not a new platform.

## Scope

1. Two new provider adapters behind the platform's existing LLM interface: Amazon Bedrock (Converse API) and Google Vertex AI, selected by config exactly like the existing providers. No changes to retrieval, ranking, or the eval harness.
2. Provider-parity eval: run the platform's existing evaluation harness (hit rate@5, MRR, Jev groundedness/relevance/completeness) against the same seeded corpus with each provider and produce a comparison table. The point is operational parity plus a cost/latency note per provider, not a model shootout.
3. IaC: the AWS side (Bedrock model access request notes + IAM policy for the caller) documented as OpenTofu in the platform's infra conventions; the GCP side (project, Vertex AI API enablement, service account) documented the same way. Code and IaC land first.

## External dependencies (do NOT block the code on these)

- Bedrock live calls need the user's AWS account (682420200839) with Bedrock model access enabled in the chosen region — a user-side console step.
- Vertex live calls need a GCP project with billing — the user does not currently have one; creating it is a user decision, not a builder task.
- Builder deliverable: adapters + IaC + eval wiring, verified against each provider's API contract with mocked/recorded responses where live access is unavailable. Live parity numbers are produced later, once the accounts exist; the design must make that a config change, not a code change.

## Acceptance criteria

- Both adapters pass the platform's existing provider contract tests.
- The eval harness runs end to end with provider=mock for both new providers and emits the comparison table format.
- A short runbook section states exactly which console steps the user must do per provider to enable live calls, and the one config change that then activates each.

## CV framing

No new CV line. Once live numbers exist, the Agentic Retrieval Platform bullet gains "evaluated across Azure OpenAI, Amazon Bedrock, and Vertex AI" with the parity figures.
