defmodule FleetLive.FleetTest do
  use FleetLive.DataCase, async: false

  alias FleetLive.{Devices, Fixtures, Fleet, Reading, Wait}

  defp unique_site, do: "t#{System.unique_integer([:positive])}"

  defp reading(opts), do: elem(Reading.parse(Fixtures.envelope(opts)), 1)

  test "ingest updates the device, and an older sequence number is ignored" do
    site = unique_site()
    {:ok, _pid} = Fleet.ensure(site)

    Fleet.ingest(site, reading(site: site, seq: 2, pct: 40.0))
    Fleet.ingest(site, reading(site: site, seq: 1, pct: 99.0))
    :ok = Fleet.sync(site)

    assert [%{battery_pct: 40.0}] = Fleet.snapshot(site).rows
    assert Wait.until(fn -> length(Devices.last_known(site)) == 1 end)
  end

  test "last-known state is written to PostgreSQL and reloaded after the fleet restarts" do
    site = unique_site()
    {:ok, pid} = Fleet.ensure(site)

    Fleet.ingest(site, reading(site: site, seq: 5, pct: 22.0, flags: ["battery_low"]))
    assert Wait.until(fn -> length(Devices.last_known(site)) == 1 end)

    :ok = DynamicSupervisor.terminate_child(FleetLive.FleetSupervisor, pid)
    {:ok, _pid} = Fleet.ensure(site)

    assert [%{battery_pct: 22.0, error_flags: ["battery_low"]}] = Fleet.snapshot(site).rows
  end

  test "the database write never moves a device back to an older sequence number" do
    site = unique_site()
    newer = reading(site: site, seq: 9, pct: 10.0)
    older = reading(site: site, seq: 3, pct: 90.0)

    Devices.upsert(site, newer, System.system_time(:millisecond))
    Devices.upsert(site, older, System.system_time(:millisecond))

    assert [%{seq: 9, battery_pct: 10.0}] = Devices.last_known(site)
  end
end
