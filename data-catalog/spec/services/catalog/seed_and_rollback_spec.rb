require "rails_helper"

RSpec.describe "catalog seed and rollback" do
  describe "Catalog::SeedImporter" do
    it "imports the catalog file so the served document matches it exactly" do
      seed_catalog!
      expected = JSON.parse(JSON.generate(YAML.safe_load_file(CatalogHelpers::SEED_FILE)))

      expect(Catalog::Diff.lines(expected, CatalogVersion.latest.document)).to eq([])
    end

    it "is one-time: a second import is refused" do
      seed_catalog!
      expect { seed_catalog! }.to raise_error(Catalog::SeedError, /one-time/)
    end

    it "refuses a file whose vocabulary drifted from Catalog::Vocabulary" do
      Tempfile.create(["drift", ".yaml"]) do |file|
        data = YAML.safe_load_file(CatalogHelpers::SEED_FILE)
        data["classes"]["pii"]["description"] = "changed"
        file.write(data.to_yaml)
        file.flush

        expect { Catalog::SeedImporter.call(file.path) }.to raise_error(Catalog::SeedError, /classes differ/)
      end
    end
  end

  describe "rollback by re-publishing an earlier version" do
    it "restores the working catalog and publishes it as a new version, with every change audited" do
      seed_catalog!
      good = CatalogVersion.latest
      actor = issue_key("admin").first

      # A bad publish: retention cut from 2 years to 1 day, and a reader pass-through on pii.
      Dataset.find_by!(name: "orders").retention_policy
             .change!({days: 1}, actor:, reason: "bad: typo for 1 year")
      MaskingRule.find_by!(role: "reader", classification: "pii").change!({treatment: "raw"}, actor:, reason: "bad")
      bad = CatalogVersion.publish!(actor:, reason: "publish the bad change")
      expect(bad.document).not_to eq(good.document)

      rolled = good.republish!(actor:, reason: "bad publish, revert")

      expect(rolled.id).to be > bad.id
      expect(rolled.document).to eq(good.document)
      expect(rolled.source_version_id).to eq(good.id)
      expect(Catalog::Snapshot.build).to eq(good.document)

      # Each restored row is its own audited write, reasoned as a rollback.
      restores = ChangeRecord.where(reason: "rollback to version #{good.id}: bad publish, revert")
      expect(restores.pluck(:action)).to contain_exactly("retention_policy.update", "masking_rule.update")
      publish = ChangeRecord.find_by!(action: "catalog_version.republish", target_id: rolled.id)
      expect(publish.after).to include("source_version_id" => good.id)
    end
  end
end
