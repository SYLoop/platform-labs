# Seeded vulnerable fixture (intentional)

This directory exists only to prove that the SecurityScan gate fires. It is
excluded from the main-tree scan (`.semgrepignore`, Trivy `--skip-dirs`) and
scanned on its own by `scripts/stage-securityscan.sh fixture`, which must fail.

- `requirements.txt` pins PyYAML 5.3.1 (CVE-2020-14343, arbitrary code
  execution in `full_load`) and requests 2.19.1 (CVE-2018-18074, credentials
  leaked on an HTTPS->HTTP redirect). Trivy reports them as CRITICAL/HIGH.
- `loader.py` calls `yaml.load` without a safe loader, which Semgrep flags.

Nothing here is imported, installed or deployed.
