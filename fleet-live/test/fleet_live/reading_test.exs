defmodule FleetLive.ReadingTest do
  use ExUnit.Case, async: true

  alias FleetLive.{Fixtures, Reading}

  test "parses a telemetry envelope into a reading" do
    assert {:ok, reading} =
             Reading.parse(Fixtures.envelope(site: "lab", device: "vdev-007", seq: 42, pct: 61.5))

    assert reading.site == "lab"
    assert reading.device_id == "vdev-007"
    assert reading.seq == 42
    assert reading.battery_pct == 61.5
    assert reading.position == %{x: 1.5, y: -2.0, heading: 90.0}
    assert reading.error_flags == []
    assert %DateTime{} = reading.ts
  end

  test "a null position (virtual robot) parses as nil" do
    body = Fixtures.envelope(robot_class: "virtual", position: nil)
    assert {:ok, %{position: nil, robot_class: "virtual"}} = Reading.parse(body)
  end

  test "keeps only known error flags" do
    body = Fixtures.envelope(flags: ["estop", "motor_overtemp"])
    assert {:ok, %{error_flags: ["estop", "motor_overtemp"]}} = Reading.parse(body)
  end

  test "rejects other channels and malformed payloads" do
    state_body =
      Fixtures.envelope() |> Jason.decode!() |> Map.put("channel", "state") |> Jason.encode!()

    assert Reading.parse(state_body) == {:error, :not_telemetry}

    broken =
      Fixtures.envelope()
      |> Jason.decode!()
      |> put_in(["payload", "battery"], %{"pct" => "full"})
      |> Jason.encode!()

    assert Reading.parse(broken) == {:error, :invalid_telemetry}

    assert {:error, %Jason.DecodeError{}} = Reading.parse("not json")
  end
end
