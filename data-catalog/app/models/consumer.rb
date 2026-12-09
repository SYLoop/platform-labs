# A service that reads the catalog. It pins the catalog version it runs against.
# It is stale when the pin is not the latest published version.
class Consumer < ApplicationRecord
  include Auditable

  belongs_to :pinned_version, class_name: "CatalogVersion", optional: true

  validates :name, presence: true, uniqueness: true,
                   format: {with: /\A[a-z0-9][a-z0-9-]*\z/, message: "lowercase letters, digits, dashes"}
  validates :pinned_version, presence: true, if: :pinned_version_id?

  def self.register!(attrs, actor:, reason:)
    raise Catalog::ReasonRequired, "reason is required" if reason.blank?

    attrs = attrs.symbolize_keys
    transaction do
      consumer = create!(attrs)
      ChangeRecord.record!(action: "consumer.register", target_type: "Consumer", target_id: consumer.id,
                           before: nil, after: attrs, reason:, actor:)
      consumer
    end
  end

  def stale?
    pinned_version_id != CatalogVersion.maximum(:id)
  end

  def change!(attrs, actor:, reason:)
    audited_update!(attrs.symbolize_keys, actor:, reason:, action: "consumer.update")
  end
end
