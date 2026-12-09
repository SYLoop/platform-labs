require "rails_helper"

RSpec.describe "OpenAPI document" do
  it "documents every /api route with the same verb and path" do
    doc = YAML.safe_load_file(Rails.root.join("openapi/openapi.yaml"))
    documented = doc.fetch("paths").flat_map do |path, operations|
      operations.keys.grep(/\A(get|post|patch|delete)\z/).map { |verb| [verb.upcase, path] }
    end

    routes = Rails.application.routes.routes.filter_map do |route|
      path = route.path.spec.to_s.delete_suffix("(.:format)")
      next unless path.start_with?("/api/")
      next if route.verb == "PUT" # PATCH is documented; PUT is the same action

      [route.verb, path.gsub(/:(\w+)/, '{\1}')]
    end

    expect(routes.uniq - documented).to be_empty
  end
end
