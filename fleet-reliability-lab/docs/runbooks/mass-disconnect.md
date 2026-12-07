# Mass disconnect

Symptom: `fleetsim_devices_connected` drops and `device-freshness` burns.

FI-01 marks a fraction of virtual devices stale in the store. Resume them by restarting fleetsim without `KillFraction`. A broker restart (FI-03) is `docker restart` on the lab EMQX container only, and only when it carries `lab.fleet-reliability/owned=true`.
