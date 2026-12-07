# ADR 002: EdgeX 4.0.2, not KubeEdge

Device management is EdgeX Foundry 4.0.2 on a single-node K3s, with the twin in shared Postgres. KubeEdge would have needed CloudCore and EdgeCore on the same VM. That path is not built. The Helm values in `deploy/k3s/edgex-values.yaml` are not applied in this build. The EdgeX 4.0 LTS end date is still unverified.
