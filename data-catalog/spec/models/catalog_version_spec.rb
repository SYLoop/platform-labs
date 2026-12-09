require "rails_helper"

RSpec.describe CatalogVersion do
  before { seed_catalog! }

  let(:version) { CatalogVersion.latest }

  describe "immutability" do
    it "refuses updates to a published version" do
      expect { version.update!(reason: "edited afterwards") }.to raise_error(ActiveRecord::ReadOnlyRecord)
      expect(version.reload.reason).to start_with("initial version from seed")
    end

    it "refuses deletion" do
      expect { version.destroy }.to raise_error(ActiveRecord::ReadOnlyRecord)
      expect(CatalogVersion.exists?(version.id)).to be true
    end
  end

  describe ".publish!" do
    it "snapshots the working catalog and records the publish in the audit trail" do
      published = CatalogVersion.publish!(actor: "system:spec", reason: "no-op publish")

      expect(published.document).to eq(version.document)
      expect(published.sha256).to eq(Catalog::Canonical.sha256(published.document))
      expect(ChangeRecord.where(action: "catalog_version.publish", target_id: published.id).count).to eq(1)
    end

    it "requires a reason" do
      expect { CatalogVersion.publish!(actor: "system:spec", reason: " ") }
        .to raise_error(Catalog::ReasonRequired)
    end

    it "refuses a publish that adds public -> pii without confirm_breaking" do
      column("customers", "country").change!({classification: "pii"}, actor: "system:spec",
                                              reason: "test", confirm_breaking: true)

      expect { CatalogVersion.publish!(actor: "system:spec", reason: "publish") }
        .to raise_error(Catalog::BreakingChangeError, /customers\.country/)
      expect(CatalogVersion.count).to eq(1)
    end

    it "enqueues the consumer notification job once the publish commits" do
      expect { CatalogVersion.publish!(actor: "system:spec", reason: "notify") }
        .to have_enqueued_job(CatalogPublishedJob)
    end

    it "stays published when the notification cannot be enqueued (consumers can still pull)" do
      allow(CatalogPublishedJob).to receive(:perform_later).and_raise(StandardError, "redis down")

      published = CatalogVersion.publish!(actor: "system:spec", reason: "no redis")

      expect(CatalogVersion.latest.id).to eq(published.id)
    end
  end
end
