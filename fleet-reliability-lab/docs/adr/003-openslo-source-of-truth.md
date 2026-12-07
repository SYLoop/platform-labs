# ADR 003: OpenSLO is the source of truth

SLOs are authored as OpenSLO v1. Pyrra cannot ingest OpenSLO, so `tools/openslo2pyrra` emits Pyrra objects and `pyrra generate` emits Prometheus rules. `oslo` v0.13.0 treats `good` and `bad` as mutually exclusive, so a ratio that has a bad selector is authored with `bad` and `total` only.
