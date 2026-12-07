# S-G1: CpuLidar packages

Fetched 2026-12-07.

OSRF Noble amd64 stable Packages index:

- `libgz-sim8` 8.16.0-1~noble
- `libgz-sim8-plugins` 8.16.0-1~noble
- `gz-sim8-cli` 8.16.0-1~noble
- `libgz-sensors8` 8.4.0-1~noble

Jammy amd64 `libgz-sim8` was 8.15.0-1~jammy.

`ros-jazzy-gz-sim-vendor` 0.0.13-1noble.20261031.125555 describes gz-sim8 8.15.0. Stock `ros-jazzy-ros-gz` does not install CpuLidar. A later sim image adds the OSRF Noble apt repo, or uses `gpu_lidar`.

RTF, scan rate, RSS, and render time were not measured. Gazebo was not started, so T1–T4 were not evaluated and Webots was not selected.
