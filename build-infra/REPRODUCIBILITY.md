# Reproducibility record: agent-control-plane

Two clean builds of the Go binaries and the rules_oci image produce identical
SHA-256 hashes and an identical image digest. Recorded 2026-12-09 on the
verification host (Linux 6.18, 4 vCPU).

## Inputs (pinned)

- Bazel 9.3.3 (`agent-control-plane/.bazelversion`), run through bazelisk v1.25.0.
- Go SDK 1.27.3 linux-amd64, sha256
  `65efbc80fdc1fa2cd2631cad5b481777a68e8725f34e89f50fc6ac714e379b40`
  (`go_sdk.download` in `MODULE.bazel`). The host Go (1.24.7) is not on PATH.
- rules_go 0.65.0, gazelle 0.54.0, rules_oci 2.3.5, rules_pkg 1.4.0.
- Base image `gcr.io/distroless/static-debian12:nonroot`, index digest
  `sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab`.
- Module graph: `MODULE.bazel.lock` (lockfile mode `error`).
- Build flags: `--nostamp`, `--@io_bazel_rules_go//go/config:pure`
  (CGO off), `--incompatible_strict_action_env`.

## The builds

| Build | Source tree | Output base | Why |
|---|---|---|---|
| A | `…/worktrees/agent-a03bfdd3da6029c92/agent-control-plane` | new, `ob-A` | clean build, from empty |
| B | a copy of the tree at a different path (`…/scratchpad/repro-B/agent-control-plane`) | new, `ob-B` | different source path and output base |
| F | the same tree as A, after the final commit of the Bazel work | new, `ob-F` | final-tree check |

Command (each build, in its own output base):

```bash
cd agent-control-plane
bazel --output_base="$OB" build //cmd/control-plane:control-plane //cmd/agent-sim:agent-sim //:image
```

## Results

| Artifact | Build A | Build B | Build F |
|---|---|---|---|
| `control-plane` (SHA-256) | `c64ab5084f2c40a25a999f86709257d629b49602924123dcd7d03fe621d638df` | same | same |
| `agent-sim` (SHA-256) | `76a7b986aa9aa83f361495c8bbda7484d217b26ffbe7834d0c8cfa28819bc4a1` | same | same |
| Image manifest digest (`bazel-bin/image/index.json`) | `sha256:8715048ea2763523b0725ee2f3cd3157986b191f1af07b06fa1b7054015f8851` | same | same |

Read the binaries with
`sha256sum "$(bazel --output_base="$OB" info execution_root)/bazel-out/k8-fastbuild/bin/cmd/control-plane/control-plane_/control-plane"`
and the digest with
`grep -o '"digest": "sha256:[0-9a-f]*"' bazel-bin/image/index.json | head -1`.

The image digest covers the layers, so the layer tarballs are identical as well.
Layer mtimes are fixed by `pkg_tar`'s `portable_mtime` (default `True`, rules_pkg
1.4.0), and the image is built from the same two binaries.

Build B also changed the absolute source and execroot paths, and the binaries still
match. So no build path is embedded in the output.

## What this proves, and what it does not

- Proves: from empty output bases, on one machine, with different source paths, the
  Go binaries and the image are byte-identical.
- Does not prove: identical outputs across machines (for example CI and a developer
  laptop). That needs the same hashes from a GitHub Actions run, which is not done
  here (open item). The CI workflow builds with a disk cache only.
- Does not prove: anything about the Dockerfile image. The Bazel image is a separate
  artifact and is not deployed (see `agent-control-plane/BUILD-REPORT.md`).
