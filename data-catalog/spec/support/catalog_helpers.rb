module CatalogHelpers
  SEED_FILE = Rails.root.join("../real-time-data-platform/catalog/classification.yaml").to_s

  # Loads the real catalog file as version 1 (rolled back after each example).
  def seed_catalog!
    Catalog::SeedImporter.call(SEED_FILE, actor: "system:spec")
  end

  # Returns [key, token]; the token is what a client sends as a Bearer header.
  def issue_key(scope = "admin")
    ApiKey.issue!(name: "spec-#{scope}-#{SecureRandom.hex(3)}", scope:, actor: "system:spec", reason: "spec setup")
  end

  def auth_headers(scope = "admin")
    _key, token = issue_key(scope)
    {"Authorization" => "Bearer #{token}"}
  end

  def column(dataset, name)
    Dataset.find_by!(name: dataset).classifications.find_by!(column_name: name)
  end
end

RSpec.configure do |config|
  config.include CatalogHelpers
end
