# An immutable, published snapshot of the whole catalog. Once persisted it is
# never updated or deleted: a bad publish is undone by republishing an older
# version, which creates a new version and an audit trail entry.
class CatalogVersion < ApplicationRecord
  belongs_to :api_key, optional: true
  belongs_to :source_version, class_name: "CatalogVersion", optional: true

  validates :document, :sha256, :reason, :actor, presence: true
  validate :document_is_a_hash

  after_create_commit :enqueue_notification

  def readonly?
    persisted? || super
  end

  def destroy(*)
    raise ActiveRecord::ReadOnlyRecord, "published catalog versions are immutable"
  end

  def self.latest
    order(:id).last
  end

  # Snapshot the working catalog as a new immutable version. A public -> pii
  # change against the previous version needs confirm_breaking.
  def self.publish!(actor:, reason:, confirm_breaking: false, source_version: nil)
    raise Catalog::ReasonRequired, "reason is required" if reason.blank?

    previous = latest
    document = Catalog::Snapshot.build
    breaking = previous ? Catalog::Snapshot.breaking_changes(previous.document, document) : []
    if breaking.any? && !confirm_breaking
      raise Catalog::BreakingChangeError, "publish adds public -> pii changes (#{breaking.join(", ")}): confirm_breaking required"
    end

    transaction do
      version = create!(document:, sha256: Catalog::Canonical.sha256(document), reason:,
                        source_version:, breaking_changes: breaking, created_at: Time.current,
                        **ChangeRecord.actor_fields(actor))
      ChangeRecord.record!(action: source_version ? "catalog_version.republish" : "catalog_version.publish",
                           target_type: "CatalogVersion", target_id: version.id,
                           before: {previous_version_id: previous&.id},
                           after: {version_id: version.id, sha256: version.sha256,
                                   source_version_id: source_version&.id, breaking_changes: breaking,
                                   confirm_breaking: breaking.any?},
                           reason:, actor:)
      version
    end
  end

  # Re-publish this version: restore the working catalog to its document (each
  # changed row audited), then publish that as a new version.
  def republish!(actor:, reason:, confirm_breaking: false)
    raise Catalog::ReasonRequired, "reason is required" if reason.blank?

    transaction do
      Catalog::Restore.call(document, actor:, reason: "rollback to version #{id}: #{reason}",
                                      confirm_breaking:)
      self.class.publish!(actor:, reason:, confirm_breaking:, source_version: self)
    end
  end

  private

  def document_is_a_hash
    errors.add(:document, "must be a JSON object") unless document.is_a?(Hash)
  end

  # Runs after commit: the version is already published, so a failed enqueue must not
  # look like a failed publish. Consumers without a webhook pull staleness anyway.
  def enqueue_notification
    CatalogPublishedJob.perform_later(id)
  rescue StandardError => error
    Rails.logger.error("catalog.published notification not enqueued for version #{id}: #{error.class}: #{error.message}")
  end
end
