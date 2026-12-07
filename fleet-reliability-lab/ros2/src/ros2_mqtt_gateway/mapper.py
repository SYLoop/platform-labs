"""Pure mapping from a ROS-shaped dict to telemetry-v1.

This module does not import rclpy. gz_bridge calls it with pose text from
`gz topic` on the lab world. Battery in that path is a fixed lab value.
"""


def telemetry_from_ros(device_id, seq, ts, odom, battery, error_flags=None):
    """Build a telemetry-v1 object for robot_class=sim.

    odom is {x, y, heading}. battery is {pct, voltage}.
    """
    if error_flags is None:
        error_flags = []
    return {
        "schema_version": 1,
        "device_id": device_id,
        "robot_class": "sim",
        "seq": seq,
        "ts": ts,
        "uptime_ms": 0,
        "position": {
            "x": float(odom["x"]),
            "y": float(odom["y"]),
            "heading": float(odom["heading"]),
        },
        "battery": {"pct": float(battery["pct"]), "voltage": float(battery["voltage"])},
        "motor_temp_c": [],
        "error_flags": list(error_flags),
        "link": {"rssi": None, "latency_ms_hint": 0},
        "fw_version": "v0.1.0",
    }


def topic(site, device_id, channel):
    return "fleet/v1/%s/%s/%s" % (site, device_id, channel)
