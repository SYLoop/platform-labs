require "rails_helper"

RSpec.describe CatalogPublishedJob do
  before { seed_catalog! }

  let(:version) { CatalogVersion.latest }

  it "posts the publish to each consumer with a webhook, flagged stale until it re-pins" do
    Consumer.register!({name: "masking-generator", webhook_url: "http://consumer.test/hook",
                        pinned_version_id: version.id}, actor: "system:spec", reason: "onboard")
    newer = CatalogVersion.publish!(actor: "system:spec", reason: "newer")
    expected = ["catalog.published", newer.id, true]
    stub = stub_request(:post, "http://consumer.test/hook")
           .with { |req| JSON.parse(req.body).values_at("event", "version_id", "stale") == expected }
           .to_return(status: 200)

    described_class.perform_now(newer.id)

    expect(stub).to have_been_requested
  end

  it "fails when a webhook answers non-2xx, so the job retries" do
    Consumer.register!({name: "reverse-etl", webhook_url: "http://consumer.test/fail"}, actor: "system:spec", reason: "onboard")
    stub_request(:post, "http://consumer.test/fail").to_return(status: 503)

    expect { described_class.perform_now(version.id) }.to raise_error(RuntimeError, /answered 503/)
  end

  it "skips consumers without a webhook: they pull the staleness status instead" do
    Consumer.register!({name: "retention-job"}, actor: "system:spec", reason: "onboard")
    expect { described_class.perform_now(version.id) }.not_to raise_error
  end
end
