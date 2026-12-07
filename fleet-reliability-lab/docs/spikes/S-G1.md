# S-G1: CpuLidar, and the 2-robot run

Fetched and run on 2026-12-07.

The image is `fleetlab-gz:8.16.0`, built from Ubuntu 24.04 and the OSRF Noble apt archive. It does not install ROS 2 Jazzy. The Jazzy vendor package `ros-jazzy-gz-sim-vendor` 0.0.13 describes gz-sim 8.15.0 and does not ship CpuLidar.

Packages in the image:

- `gz-harmonic` 1.0.0-1~noble
- `gz-sim8-cli` 8.16.0-1~noble
- `libgz-sim8` 8.16.0-1~noble
- `libgz-sim8-plugins` 8.16.0-1~noble
- `libgz-sensors8` 8.4.0-1~noble

`libgz-sim-cpu-lidar-system.so` and `libgz-sim-imu-system.so` are installed. `ros2/worlds/lab_2robots.sdf` ran headless. Both robots published lidar and IMU.

On this 4 vCPU host, 15 one-minute buckets from 21:42:36Z to 21:58:15Z had mean RTF **0.999976** (minimum bucket 0.998255). The container was about 68 MiB. The lidar topic delivered 199 frames in 20 s (9.95 Hz). Five clean restarts each reached the sensor topics in 3.3 s. T1–T4 did not fire. Four robots were not run. ROS `/scan` was not measured because there is no ROS graph in the image. Webots was not started.

Numbers: `evidence/gazebo-rtf.json` and TEST-REPORT.md.
