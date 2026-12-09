require "net/http"

# The image bakes the catalog file into db/seed/; a repo checkout reads it in place.
def seed_path
  ENV.fetch("CATALOG_SEED_PATH") do
    [Rails.root.join("db/seed/classification.yaml"),
     Rails.root.join("../real-time-data-platform/catalog/classification.yaml")].find(&:exist?).to_s
  end
end

# The document the API serves for CATALOG_VERSION (default: latest): over HTTP when
# CATALOG_API_URL is set (what consumers see), else from the database.
def served_document
  base = ENV["CATALOG_API_URL"]
  version = ENV.fetch("CATALOG_VERSION", "latest")
  unless base
    found = version == "latest" ? CatalogVersion.latest : CatalogVersion.find(version)
    return ["database version #{found.id}", found.document]
  end

  uri = URI("#{base}/api/v1/catalog_versions/#{version}")
  request = Net::HTTP::Get.new(uri, "Authorization" => "Bearer #{ENV.fetch("CATALOG_API_TOKEN")}")
  response = Net::HTTP.start(uri.host, uri.port, use_ssl: uri.scheme == "https") { |http| http.request(request) }
  abort "verify_seed: GET #{uri} answered #{response.code}" unless response.is_a?(Net::HTTPSuccess)
  body = JSON.parse(response.body)
  ["api #{base} version #{body.fetch("id")} sha256 #{body.fetch("sha256")}", body.fetch("document")]
end

namespace :catalog do
  desc "Import the catalog file as the first version (no-op once the catalog has data)"
  task import_seed: :environment do
    if Dataset.exists?
      puts "seed: catalog already has data; nothing to import"
    else
      version = Catalog::SeedImporter.call(seed_path)
      puts "seed: imported #{seed_path}; published version #{version.id} sha256 #{version.sha256}"
    end
  end

  desc "Diff the catalog file against the served latest version; an empty diff means the seed matches"
  task verify_seed: :environment do
    expected = JSON.parse(JSON.generate(YAML.safe_load_file(seed_path)))
    source, served = served_document
    lines = Catalog::Diff.lines(expected, served)
    puts "verify_seed: file=#{seed_path}"
    puts "verify_seed: served=#{source}"
    lines.each { |line| puts "  #{line}" }
    puts "verify_seed: diff lines=#{lines.size}"
    abort "verify_seed: diff is not empty" if lines.any?
  end
end

namespace :api_keys do
  desc "Issue an API key; the token is printed once: rails 'api_keys:issue[name,scope]' REASON=..."
  task :issue, %i[name scope] => :environment do |_task, args|
    key, token = ApiKey.issue!(name: args[:name], scope: args[:scope], actor: "system:cli",
                               reason: ENV.fetch("REASON", "issued with rake api_keys:issue"))
    puts "api_key id=#{key.id} name=#{key.name} scope=#{key.scope}"
    puts "token (shown once): #{token}"
  end
end
