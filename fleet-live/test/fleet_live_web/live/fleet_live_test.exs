defmodule FleetLiveWeb.FleetLiveTest do
  use FleetLiveWeb.ConnCase, async: false

  import Phoenix.LiveViewTest

  alias FleetLive.{Devices, Fixtures, Fleet, Reading, Wait}

  defp unique_site, do: "t#{System.unique_integer([:positive])}"

  test "a telemetry event changes the rendered page", %{conn: conn} do
    site = unique_site()
    {:ok, view, html} = live(conn, "/?site=#{site}")
    assert html =~ "No devices have reported yet."

    {:ok, reading} =
      Reading.parse(Fixtures.envelope(site: site, pct: 73.0, flags: ["motor_overtemp"]))

    Fleet.ingest(site, reading)
    :ok = Fleet.sync(site)

    assert Wait.until(fn -> has_element?(view, "#device-vdev-001", "73%") end)
    assert has_element?(view, "#device-vdev-001 .flag", "motor_overtemp")
    assert has_element?(view, "#error-rate", "100.0%")
    assert has_element?(view, "#devices-online", "1 / 1")
    assert Wait.until(fn -> Devices.last_known(site) != [] end)
  end

  test "a silent stream shows the staleness banner and keeps the last-known values", %{conn: conn} do
    site = unique_site()
    {:ok, view, _html} = live(conn, "/?site=#{site}")

    {:ok, reading} = Reading.parse(Fixtures.envelope(site: site, pct: 55.0))
    Fleet.ingest(site, reading)
    :ok = Fleet.sync(site)
    assert Wait.until(fn -> has_element?(view, "#device-vdev-001", "55%") end)

    # The test fleet's stream threshold is 300 ms; send nothing and wait for the banner.
    assert Wait.until(fn -> has_element?(view, "#stale-banner") end)
    assert has_element?(view, "#stale-banner", "Showing last-known values.")
    assert has_element?(view, "#device-vdev-001", "55%")
    assert has_element?(view, "tr.last-known#device-vdev-001")
    assert Wait.until(fn -> Devices.last_known(site) != [] end)
  end
end
