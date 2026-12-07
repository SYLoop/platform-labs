# ADR 001: EMQX 6.3.3, single node, BSL 1.1

EMQX is BSL 1.1 from 5.9.0. The additional-use grant covers one node when the lab is not offered as a hosted service. This lab runs one container and makes no clustering or HA claim. The fallback if the pin fails to boot is 5.9.4, then Mosquitto 2.x.
