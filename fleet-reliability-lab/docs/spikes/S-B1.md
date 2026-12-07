# S-B1: EMQX 6.3.3 boot and a 30-minute hold

`emqx/emqx:6.3.3` starts without a licence file. The log reports the EMQX community licence for a single-node internal environment. The image is EMQX Enterprise 6.3.3 under that community licence. No HA is claimed.

Anonymous CONNECT is accepted until a password authenticator exists, then it returns CONNACK 0x05. `authorization.no_match` is deny. `make up-core` supplies the dashboard password. The compose file does not contain it.

A 30-minute hold of 200 `lan-good` devices is in `evidence/soak-200-30m.json`. Streams started empty. Ingest accepted **372000** messages, with **0** duplicates and **0** drops. JetStream stored the same 372000. Mean ingest freshness was **0.170 s**. EMQX's highest memory sample was **380.8 MiB** of the 768 MiB limit, at 48.64% CPU. That meets the "hold 200 clients" line on this VM. It is not an HA result.

An earlier 12 s run reused device ids inside the dedupe window. That run is not this hold.
