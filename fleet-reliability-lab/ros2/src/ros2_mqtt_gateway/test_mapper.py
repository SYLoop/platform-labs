import math
import unittest

from gz_bridge import command_ack, poses_from_gz_text
from mapper import telemetry_from_ros, topic


class MapperTest(unittest.TestCase):
    def test_sim_telemetry_keeps_position(self):
        body = telemetry_from_ros(
            "sim-robot-01",
            120,
            "2026-12-06T12:00:00.500Z",
            {"x": 1.2, "y": 3.4, "heading": 90.0},
            {"pct": 87.0, "voltage": 24.1},
        )
        self.assertEqual(body["robot_class"], "sim")
        self.assertEqual(body["position"]["x"], 1.2)
        self.assertEqual(
            topic("lab", "sim-robot-01", "telemetry"),
            "fleet/v1/lab/sim-robot-01/telemetry",
        )


class PoseTextTest(unittest.TestCase):
    def test_reads_position_and_yaw(self):
        text = """
pose {
  name: "robot_01"
  position {
    x: -2
    y: 0.5
    z: 0.25
  }
  orientation {
    x: 0
    y: 0
    z: 0.70710678
    w: 0.70710678
  }
}
"""
        poses = poses_from_gz_text(text)
        self.assertAlmostEqual(poses["robot_01"]["x"], -2)
        self.assertAlmostEqual(poses["robot_01"]["y"], 0.5)
        self.assertAlmostEqual(poses["robot_01"]["heading"], math.pi / 2, places=5)


class CommandAckTest(unittest.TestCase):
    def test_completed_ack_shape(self):
        from datetime import datetime, timezone
        now = datetime(2026, 12, 7, 21, 0, 0, tzinfo=timezone.utc)
        body = command_ack("7f9c24e8-3b17-4c22-9d0a-5e6f18a2b041", "completed", now)
        self.assertEqual(body["status"], "completed")
        self.assertEqual(body["schema_version"], 1)
        self.assertTrue(body["ts"].endswith("Z"))


if __name__ == "__main__":
    unittest.main()
