# Enqueued on commit of a published version. Delivery model: webhook push to
# consumers that register a webhook_url; a non-2xx answer raises, so Sidekiq
# retries. Consumers without a webhook learn about the new version by pulling:
# GET /api/v1/consumers/:name reports stale: true until they re-pin.
class CatalogPublishedJob < ApplicationJob
  queue_as :default

  def perform(version_id)
    version = CatalogVersion.find(version_id)
    Consumer.where.not(webhook_url: [nil, ""]).find_each do |consumer|
      uri = URI(consumer.webhook_url)
      body = {event: "catalog.published", version_id: version.id, sha256: version.sha256,
              pinned_version_id: consumer.pinned_version_id, stale: consumer.stale?}.to_json
      response = Net::HTTP.start(uri.host, uri.port, use_ssl: uri.scheme == "https",
                                 open_timeout: 5, read_timeout: 10) do |http|
        http.post(uri.request_uri, body, "Content-Type" => "application/json")
      end
      raise "webhook to #{consumer.name} answered #{response.code}" unless response.is_a?(Net::HTTPSuccess)
    end
  end
end
