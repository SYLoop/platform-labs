"""Publish sim telemetry from gz pose text into EMQX via mapper.py.

Runs inside the Gazebo container. It does not import rclpy. Pose lines come
from `gz topic` on /world/lab_2robots/pose/info. Battery is a fixed lab value
because this world has no battery plugin. A pause command on the device cmd
topic is acked completed. That ack is the contract path, not a Nav2 action.
"""
import json
import os
import subprocess
import sys
import time
from datetime import datetime, timezone

import mapper

try:
    import paho.mqtt.client as mqtt
except ImportError:  # pragma: no cover
    mqtt = None


ROBOTS = ("robot_01", "robot_02")
DEVICE = {"robot_01": "sim-robot-01", "robot_02": "sim-robot-02"}


def _yaw(qx, qy, qz, qw):
    import math
    return math.atan2(2.0 * (qw * qz + qx * qy), 1.0 - 2.0 * (qy * qy + qz * qz))


def poses_from_gz_text(text):
    """Pull model name, x, y, and heading out of gz topic text.

    Pose info lists models as pose { name position { x y } orientation { x y z w } }.
    Heading is yaw in radians from the quaternion. This is not a protobuf parser.
    """
    found = {}
    current = None
    section = None
    quat = {}
    for raw in text.splitlines():
        line = raw.strip()
        if line.startswith("name:"):
            if current and quat:
                found.setdefault(current, {})["heading"] = _yaw(quat.get("x", 0), quat.get("y", 0), quat.get("z", 0), quat.get("w", 1))
            current = line.split(":", 1)[1].strip().strip('"')
            section = None
            quat = {}
            found.setdefault(current, {})
        elif current and line.startswith("position"):
            section = "position"
        elif current and line.startswith("orientation"):
            section = "orientation"
        elif current and section == "position" and line[:2] in ("x:", "y:"):
            found[current][line[0]] = float(line.split(":", 1)[1])
        elif current and section == "orientation" and line[:2] in ("x:", "y:", "z:", "w:"):
            quat[line[0]] = float(line.split(":", 1)[1])
        elif line.startswith("}"):
            if section == "orientation" and current:
                found[current]["heading"] = _yaw(quat.get("x", 0), quat.get("y", 0), quat.get("z", 0), quat.get("w", 1))
            section = None
    return found


def command_ack(command_id, status, now):
    return {
        "schema_version": 1,
        "command_id": command_id,
        "status": status,
        "ts": now.strftime("%Y-%m-%dT%H:%M:%S.%fZ"),
    }


def on_command(client, userdata, msg):
    try:
        body = json.loads(msg.payload)
    except (ValueError, TypeError):
        return
    command_id = body.get("command_id")
    if not command_id:
        return
    ack = command_ack(command_id, "completed", datetime.now(timezone.utc))
    client.publish(mapper.topic("lab", userdata, "cmd-ack"), json.dumps(ack), qos=1)
    print("ack %s %s" % (userdata, command_id), flush=True)


def mqtt_client(client_id):
    if hasattr(mqtt, "CallbackAPIVersion"):
        return mqtt.Client(mqtt.CallbackAPIVersion.VERSION2, client_id=client_id)
    return mqtt.Client(client_id=client_id)


def gz_pose_text(topic):
    cmd = ["gz", "topic", "-e", "-t", topic, "-n", "1"]
    # This VM does not forward TCP between containers, so the bridge can run
    # on the host and ask the Gazebo container for one pose message.
    docker = os.environ.get("GZ_DOCKER")
    if docker:
        cmd = ["sudo", "docker", "exec", docker] + cmd
    proc = subprocess.run(
        cmd, capture_output=True, text=True, timeout=15, check=False,
    )
    return proc.stdout


def publish_once(client, poses, seq, now):
    sent = 0
    ts = now.strftime("%Y-%m-%dT%H:%M:%S.%fZ")
    for name in ROBOTS:
        pose = poses.get(name)
        if not pose or "x" not in pose or "y" not in pose:
            continue
        device = DEVICE[name]
        body = mapper.telemetry_from_ros(
            device, seq, ts,
            {"x": pose["x"], "y": pose["y"], "heading": pose.get("heading", 0.0)},
            {"pct": 90.0, "voltage": 24.1},
        )
        topic = mapper.topic("lab", device, "telemetry")
        client.publish(topic, json.dumps(body), qos=0)
        sent += 1
    return sent


def connect_clients(host, port, password):
    # One connection per device so the username matches the ACL.
    clients = {}
    for device in DEVICE.values():
        c = mqtt_client("dev-lab-" + device)
        c.user_data_set(device)
        c.on_message = on_command
        c.username_pw_set(device, password)
        c.connect(host, port, keepalive=30)
        c.subscribe(mapper.topic("lab", device, "cmd"), qos=1)
        c.loop_start()
        clients[device] = c
    return clients


def publish_poses(clients, poses, seq, now):
    sent = 0
    ts = now.strftime("%Y-%m-%dT%H:%M:%S.%fZ")
    for name, device in DEVICE.items():
        pose = poses.get(name)
        if not pose or "x" not in pose:
            continue
        body = mapper.telemetry_from_ros(
            device, seq, ts,
            {"x": pose["x"], "y": pose["y"], "heading": pose.get("heading", 0.0)},
            {"pct": 90.0, "voltage": 24.1},
        )
        clients[device].publish(mapper.topic("lab", device, "telemetry"), json.dumps(body), qos=0)
        sent += 1
    return sent


def main():
    if mqtt is None:
        print("paho-mqtt is not installed", file=sys.stderr)
        return 1
    host = os.environ.get("MQTT_HOST", "emqx")
    port = int(os.environ.get("MQTT_PORT", "1883"))
    password = os.environ["MQTT_PASSWORD"]
    clients = connect_clients(host, port, password)
    seq = 1
    deadline = time.time() + float(os.environ.get("BRIDGE_SECONDS", "120"))
    pose_topic = os.environ.get("GZ_POSE_TOPIC", "/world/lab_2robots/pose/info")
    while time.time() < deadline:
        if os.environ.get("GZ_SELF") == "1":
            try:
                text = gz_pose_text(pose_topic)
            except subprocess.TimeoutExpired:
                continue
        else:
            text = sys.stdin.readline()
            if not text:
                time.sleep(0.05)
                continue
            if text.strip() != "---":
                continue
            blob = []
            while True:
                line = sys.stdin.readline()
                if not line or line.strip() == "---":
                    break
                blob.append(line)
            text = "".join(blob)
        poses = poses_from_gz_text(text)
        sent = publish_poses(clients, poses, seq, datetime.now(timezone.utc))
        print("seq=%s sent=%s" % (seq, sent), flush=True)
        seq += 1
        if os.environ.get("GZ_SELF") == "1":
            time.sleep(0.5)
    for c in clients.values():
        c.loop_stop()
        c.disconnect()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
