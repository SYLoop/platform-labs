defmodule FleetLive.Fleet.ViewTest do
  use ExUnit.Case, async: true

  alias FleetLive.Fleet.View

  @cfg [stream_silent_after_ms: 10_000, device_silent_after_ms: 5_000, ingest_window_ms: 10_000]
  @now 1_000_000

  defp device(seen_ago_ms, flags \\ []) do
    %{
      seq: 1,
      ts: nil,
      robot_class: "sim",
      battery_pct: 50.0,
      battery_voltage: 12.0,
      position: nil,
      motor_temp_c: [],
      error_flags: flags,
      fw_version: "v1.0.0",
      seen_at: @now - seen_ago_ms,
      persisted_at: 0
    }
  end

  test "counts online devices, error rate and ingest rate" do
    devices = %{
      "a" => device(1_000, ["estop"]),
      "b" => device(2_000),
      "c" => device(60_000, ["imu_fault"])
    }

    arrivals = Enum.map(1..20, &(@now - &1 * 400))
    snapshot = View.build(devices, arrivals, @now - 500, @now, @cfg)

    assert snapshot.summary.devices_total == 3
    assert snapshot.summary.devices_online == 2
    # One of the two online devices has an error flag; the offline one is excluded.
    assert snapshot.summary.error_rate_pct == 50.0
    assert snapshot.summary.ingest_rate == 2.0
    refute snapshot.stream_stale?

    assert [
             %{device_id: "a", online?: true},
             %{device_id: "b"},
             %{device_id: "c", online?: false}
           ] = snapshot.rows
  end

  test "a silent stream is stale and reports how long, with last-known rows kept" do
    devices = %{"a" => device(20_000)}
    snapshot = View.build(devices, [], @now - 15_000, @now, @cfg)

    assert snapshot.stream_stale?
    assert snapshot.silent_for_s == 15
    assert snapshot.summary.devices_online == 0
    assert snapshot.summary.error_rate_pct == nil
    assert [%{device_id: "a", online?: false}] = snapshot.rows
  end

  test "no event since start-up is stale with no silence duration" do
    snapshot = View.build(%{}, [], nil, @now, @cfg)
    assert snapshot.stream_stale?
    assert snapshot.silent_for_s == nil
  end
end
