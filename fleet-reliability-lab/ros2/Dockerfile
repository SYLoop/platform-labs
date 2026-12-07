# Headless Gazebo Harmonic from the OSRF Noble apt archive, which ships
# gz-sim 8.16.0 and gz-sensors 8.4.0 (CpuLidar). The ROS Jazzy vendor
# package is gz-sim 8.15.0 and does not include that plugin, so this image
# does not install ros-jazzy-gz-sim-vendor or the rest of ROS 2 Jazzy.
# The gateway reads gz topic text and maps it with mapper.py.
FROM ubuntu:24.04

ENV DEBIAN_FRONTEND=noninteractive \
    LIBGL_ALWAYS_SOFTWARE=1 \
    OPENBLAS_NUM_THREADS=1 \
    TZ=UTC

RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl gnupg \
    && curl -fsSL https://packages.osrfoundation.org/gazebo.gpg \
      -o /usr/share/keyrings/pkgs-osrf-archive-keyring.gpg \
    && echo "deb [arch=amd64 signed-by=/usr/share/keyrings/pkgs-osrf-archive-keyring.gpg] http://packages.osrfoundation.org/gazebo/ubuntu-stable noble main" \
      > /etc/apt/sources.list.d/gazebo-stable.list \
    && apt-get update && apt-get install -y --no-install-recommends \
      gz-harmonic \
      python3 \
      python3-paho-mqtt \
    && rm -rf /var/lib/apt/lists/*

# Record the package versions that actually landed.
RUN dpkg-query -W -f '${Package} ${Version}\n' \
      gz-harmonic gz-sim8-cli libgz-sim8 libgz-sim8-plugins libgz-sensors8 \
      > /opt/gz-versions.txt && cat /opt/gz-versions.txt

WORKDIR /lab
COPY ros2/worlds /lab/worlds
COPY ros2/src/ros2_mqtt_gateway /lab/gateway
WORKDIR /lab/gateway
CMD ["gz", "sim", "-s", "-r", "--headless-rendering", "/lab/worlds/lab_2robots.sdf"]
