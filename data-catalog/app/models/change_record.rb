# Append-only audit trail: who (API key or system label), what (before/after),
# when (created_at) and why (reason, always required).
class ChangeRecord < ApplicationRecord
  belongs_to :api_key, optional: true

  validates :action, :target_type, :reason, :actor, presence: true

  # actor: an ApiKey, or a label for a system actor such as "system:seed-import".
  def self.actor_fields(actor)
    return {actor: "api_key:#{actor.name}", api_key: actor} if actor.is_a?(ApiKey)

    {actor: actor.to_s, api_key: nil}
  end

  def self.record!(action:, target_type:, target_id:, before:, after:, reason:, actor:)
    raise Catalog::ReasonRequired, "reason is required" if reason.blank?

    create!(action:, target_type:, target_id:, before:, after:, reason:,
            created_at: Time.current, **actor_fields(actor))
  end

  def readonly?
    persisted? || super
  end

  def destroy(*)
    raise ActiveRecord::ReadOnlyRecord, "audit records are append-only"
  end
end
