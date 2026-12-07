# Fleet Reliability Lab

Design-stage project in [platform-labs](../README.md). It is a self-hosted SRE
lab for a simulated robot and edge fleet on one CPU-only 8 vCPU / 15 GB VM:
Gazebo and ROS 2 robots plus 50–200 virtual MQTT devices feed one versioned
telemetry contract, with EdgeX device management, SLOs authored in OpenSLO and
converted to Pyrra burn-rate alerts, and a scripted game-day with a postmortem.

Nothing is built yet. The design, decisions and gates are in [DESIGN.md](DESIGN.md).

Build not started; follows platform-labs conventions (see real-time-data-platform/ and shared-services/)
