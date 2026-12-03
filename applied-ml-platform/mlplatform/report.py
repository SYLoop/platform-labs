"""Markdown renderings of the JSON reports (logged to MLflow, and copied
to docs/evidence by the evidence script)."""
from __future__ import annotations

COLS = ("roc_auc", "pr_auc", "precision", "recall", "f1", "brier", "log_loss", "ece")


def _table(rows: list[tuple[str, dict]]) -> str:
    out = ["| model | " + " | ".join(COLS) + " | threshold |", "|---|" + "---:|" * (len(COLS) + 1)]
    for label, m in rows:
        out.append(f"| {label} | " + " | ".join(f"{m[c]:.4f}" for c in COLS) + f" | {m['threshold']:.4f} |")
    return "\n".join(out)


def comparison_md(p: dict) -> str:
    ctx = p["context"]
    lines = [
        "# Model comparison: scikit-learn baseline vs XGBoost",
        "",
        f"Training slices 0-{ctx['train_through']} ({ctx['train_rows']} rows; the latest 15% is the chronological "
        f"validation split used for early stopping, model selection and the F1 threshold). "
        f"Holdout = slice {ctx['eval_slice']} ({ctx['holdout_rows']} rows), the next time period, never seen in "
        "training or selection.",
        "",
        "## Holdout (next time slice)",
        "",
        _table([(c["family"], c["holdout"]) for c in p["candidates"]]),
        "",
        "## Validation (latest 15% of the training window)",
        "",
        _table([(c["family"], c["validation"]) for c in p["candidates"]]),
        "",
        f"Selected (higher validation ROC AUC): **{p['selected']}**, registered as version "
        f"{p['registered_version']} with alias `champion`.",
        "",
        "## Fit time and runs",
        "",
        "| model | fit seconds | MLflow run |",
        "|---|---:|---|",
    ]
    lines += [f"| {c['family']} | {c['fit_seconds']:.3f} | `{c['run_id']}` |" for c in p["candidates"]]
    lines += ["", "## Holdout calibration (reliability table)", ""]
    for c in p["candidates"]:
        lines += [f"**{c['family']}**", "", "| bin | n | mean predicted | observed rate |", "|---|---:|---:|---:|"]
        lines += [f"| {r['bin']} | {r['n']} | {r['mean_predicted']:.4f} | {r['observed_rate']:.4f} |"
                  for r in c["holdout_calibration"]]
        lines.append("")
    ref = p.get("random_split_reference_roc_auc")
    if ref:
        lines += ["## Reference: random split (not deployable)", "",
                  "Same families on a random 80/20 split of the whole dataset (future rows leak into training), "
                  "to separate model quality from temporal drift: " +
                  ", ".join(f"{k} ROC AUC {v:.4f}" for k, v in ref.items()) + ".", ""]
    lines += ["## Time slices", "", "| slice | rows | positive rate | period |", "|---:|---:|---:|---|"]
    lines += [f"| {s['slice']} | {s['rows']} | {s['positive_rate']:.4f} | {s['period_from']} .. {s['period_to']} |"
              for s in p["slices"]]
    env = p["env"]
    lines += ["", f"Environment: Python {env['python']}, scikit-learn {env['sklearn']}, XGBoost {env['xgboost']}, "
              f"MLflow {env['mlflow']}, {env['host_cpus']} CPUs. Total elapsed {p['elapsed_seconds']} s.", ""]
    return "\n".join(lines)


def decision_md(p: dict) -> str:
    ctx, b = p["context"], p["bootstrap"]
    ch, cl = p["champion"], p["challenger"]
    lines = [
        f"# Retraining run: evaluation slice {ctx['eval_slice']}",
        "",
        f"Challenger trained on slices 0-{ctx['train_through']} ({ctx['train_rows']} rows); champion v{ch['version']} "
        f"({ch['family']}, trained through slice {ch['train_through']}). Both scored on slice {ctx['eval_slice']} "
        f"({ctx['holdout_rows']} rows).",
        "",
        _table([(f"champion v{ch['version']} ({ch['family']})", ch["holdout"]),
                (f"challenger v{cl['version']} ({cl['family']})", cl["holdout"])]),
        "",
        f"Paired bootstrap ({b['rounds']} rounds): delta AUC {b['delta_auc']:+.4f}, 90% CI "
        f"[{b['ci90_low']:+.4f}, {b['ci90_high']:+.4f}], P(challenger better) {b['p_new_better']:.3f}.",
        "",
        f"**Decision: {p['decision']}**",
        "",
    ]
    lines += [f"- {r}" for r in p["reasons"]]
    lines += ["", "Candidates on this window (selection by validation ROC AUC):", "",
              "| family | val ROC AUC | holdout ROC AUC | holdout Brier | fit s |", "|---|---:|---:|---:|---:|"]
    lines += [f"| {c['family']} | {c['validation']['roc_auc']:.4f} | {c['holdout']['roc_auc']:.4f} | "
              f"{c['holdout']['brier']:.4f} | {c['fit_seconds']:.3f} |" for c in p["candidates"]]
    lines += ["", f"MLflow parent run `{p['parent_run_id']}`; elapsed {p['elapsed_seconds']} s.", ""]
    return "\n".join(lines)
