# S-B1: EMQX 6.3.3 boot

`emqx/emqx:6.3.3` starts without a licence file. The log reports the EMQX community licence for a single-node internal environment. The image is EMQX Enterprise 6.3.3 under that community licence. No HA is claimed.

Anonymous CONNECT is accepted until a password authenticator exists, then it returns CONNACK 0x05. `authorization.no_match` is deny. `make up-core` supplies the dashboard password. The compose file does not contain it.

A 12 s hold of 200 MQTT clients is in `evidence/perf-short-run.json` and TEST-REPORT.md. EMQX's spot sample was 324.3 MiB of the 768 MiB limit, at 48.31% CPU for that one sample. It is not a 30-minute soak, so the "hold 200 clients" pass line is not met.
