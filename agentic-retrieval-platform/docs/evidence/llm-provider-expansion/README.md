# LLM Provider Expansion - evidence (mocked providers, offline)

Side project extension of the Agentic Retrieval Platform. Run on the
build box (Python 3.13, venv; also the container image, Python 3.12).

| Acceptance criterion | Result | Command | File |
|---|---|---|---|
| Both adapters pass the provider contract tests (existing generator + Bedrock + Vertex, same suite) | 45 passed, 10 skipped (the 10 are the live variants, gated). Matrix: 5 contract tests x {extractive, bedrock-mock, vertex-mock}, plus 7 adapter-contract tests x {bedrock, vertex}, adapter API-shape/config/graph tests, parity tests | `python -m pytest -v -rs` | `01-contract-test-matrix.txt` |
| Eval harness runs end to end with mocked providers and emits the comparison table | hit@5 1.00, MRR 0.917 identical across extractive/bedrock/vertex; table + `parity.json`/`parity.md` emitted; also runs inside the read-only container image | `python eval/provider_parity.py --out docs/evidence/llm-provider-expansion` | `02-parity-eval-mock.txt`, `parity.md`, `parity.json` |
| Existing harness untouched | `eval/run_evals.py` unchanged, same layer-1 numbers | `python eval/run_evals.py` | `03-existing-harness-unchanged.txt` |
| Runbook: console steps per provider + the one config change | `docs/runbook-live-providers.md` | - | - |
| IaC (AWS Bedrock IAM, GCP Vertex SA/API) | `tofu fmt -check` + `validate` pass; never applied | see file | `04-iac-and-manifests-offline.txt` |
| **Live parity numbers** (Jev g/r/c, real latency, cost) | **GATED** - needs Bedrock model access in AWS 682420200839 and a billed GCP project; see runbook | `python eval/provider_parity.py --mode live ...` | `--mode live` refuses without env (shown in 02) |

Honest limits: the mocked "model" is extractive, so parity here is
*adapter/plumbing* parity, not model quality; latency/token figures are
simulated. Jev columns read `skipped` (no OPENCODE_API_KEY).
