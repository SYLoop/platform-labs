import unittest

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


if __name__ == "__main__":
    unittest.main()
