import json
import subprocess
import sys

from eval.provider_parity import run_provider, table


def test_parity_rows_identical_retrieval_and_table_format():
    rows = [run_provider(p, "mock") for p in ("extractive", "bedrock", "vertex")]
    assert len({(r["hit_rate"], r["mrr"]) for r in rows}) == 1
    md = table(rows)
    assert md.splitlines()[0].startswith("| provider | mode | hit@5 | MRR |")
    assert len(md.strip().splitlines()) == 2 + 3
    for r in rows[1:]:
        assert r["input_tokens"] > 0


def test_cli_end_to_end_mock(tmp_path):
    p = subprocess.run([sys.executable, "eval/provider_parity.py", "--out", str(tmp_path)],
                       capture_output=True, text=True)
    assert p.returncode == 0, p.stderr
    data = json.loads((tmp_path / "parity.json").read_text())
    assert [r["provider"] for r in data["rows"]] == ["extractive", "bedrock", "vertex"]


def test_live_mode_refuses_without_gate_env(monkeypatch):
    for v in ("LLM_PROVIDER_LIVE_BEDROCK", "BEDROCK_MODEL_ID", "AWS_REGION"):
        monkeypatch.delenv(v, raising=False)
    p = subprocess.run([sys.executable, "eval/provider_parity.py", "--mode", "live",
                        "--providers", "bedrock"], capture_output=True, text=True)
    assert p.returncode != 0 and "gated" in p.stderr
