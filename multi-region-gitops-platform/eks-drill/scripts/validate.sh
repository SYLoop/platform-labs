#!/usr/bin/env bash
# Everything that can be verified without an AWS account. No credentials,
# no apply. Used by CI and for docs/evidence/offline-validation.txt.
#   scripts/validate.sh
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1
FAIL=0
step() { # step <name> <cmd...>
  local n=$1; shift; local t0; t0=$(date +%s.%N)
  if "$@" >"/tmp/eks-drill-step.log" 2>&1; then r=PASS; else r=FAIL; FAIL=1; tail -20 /tmp/eks-drill-step.log; fi
  printf '%-52s %s  %5.1fs\n' "$n" "$r" "$(python3 -c "import time;print(time.time()-$t0)")"
}
CRD='https://raw.githubusercontent.com/datreeio/CRDs-catalog/main/{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json'
tf_validate() { ( cd tofu && tofu init -backend=false -input=false -no-color >/dev/null && tofu validate -no-color ); }
tf_lint() { ( cd tofu && tflint --init --config "$PWD/.tflint.hcl" >/dev/null && tflint --config "$PWD/.tflint.hcl" --format compact ); }
helm_lint() {
  helm lint --quiet gitops/drill-apps -f gitops/test-values.yaml &&
  helm lint --quiet gitops/platform &&
  helm lint --quiet gitops/irsa-probe --set roleArn=arn:aws:iam::1:role/x --set bucket=b &&
  helm lint --quiet gitops/edge --set operatorCidr=203.0.113.7/32
}
conform() { kubeconform -strict -summary -schema-location default -schema-location "$CRD" rendered/; }
guardrails() { # the app-of-apps must carry no credentials
  ! grep -rEIi --exclude-dir=.terraform -e 'AKIA[0-9A-Z]{16}' -e 'aws_secret_access_key *[=:] *[A-Za-z0-9/+]{40}' -e 'BEGIN [A-Z ]*PRIVATE KEY' gitops tofu scripts tests docs README.md
}
trivy_cfg() { trivy config --skip-version-check --severity HIGH,CRITICAL --skip-dirs '**/.terraform/**/examples' --exit-code 1 --ignorefile tofu/.trivyignore tofu; }

step "tofu fmt -check"                       tofu fmt -check -recursive -diff tofu
step "tofu init -backend=false && validate"  tf_validate
step "tflint (terraform + aws rulesets)"     tf_lint
step "trivy config HIGH/CRITICAL (tofu/)"    trivy_cfg
step "helm lint (4 charts)"                  helm_lint
step "render all manifests (7 files)"        scripts/render.sh rendered
step "kubeconform -strict (core + CRDs)"     conform
step "shellcheck (all scripts, warnings+)"      shellcheck -x -S warning scripts/*.sh tests/run.sh
step "no credentials in tree"                guardrails
step "mocked script tests (tests/run.sh)"    tests/run.sh
step "offline tofu plan (moto, dummy creds)" scripts/offline-plan.sh
exit $FAIL
