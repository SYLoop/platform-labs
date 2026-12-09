# Service-to-service API key. The token is shown once at issue time; only its
# SHA-256 digest is stored. Scopes are hierarchical: admin > manage > read.
class ApiKey < ApplicationRecord
  include Auditable

  SCOPES = {"read" => 1, "manage" => 2, "admin" => 3}.freeze

  validates :name, presence: true
  validates :scope, inclusion: {in: SCOPES.keys}
  validates :token_digest, presence: true, uniqueness: true

  scope :active, -> { where(revoked_at: nil) }

  def self.digest(token)
    Digest::SHA256.hexdigest(token)
  end

  def self.authenticate(token)
    return nil if token.blank?

    active.find_by(token_digest: digest(token))
  end

  # Returns [key, token]. The token is not recoverable afterwards.
  def self.issue!(name:, scope:, actor:, reason:)
    raise Catalog::ReasonRequired, "reason is required" if reason.blank?

    token = "dcat_#{SecureRandom.hex(32)}"
    key = transaction do
      created = create!(name:, scope:, token_digest: digest(token))
      ChangeRecord.record!(action: "api_key.issue", target_type: "ApiKey", target_id: created.id,
                           before: nil, after: {name:, scope:}, reason:, actor:)
      created
    end
    [key, token]
  end

  def allows?(required_scope)
    SCOPES.fetch(scope) >= SCOPES.fetch(required_scope)
  end

  def revoke!(actor:, reason:)
    raise Catalog::Error, "already revoked" if revoked_at

    audited_update!({revoked_at: Time.current}, actor:, reason:, action: "api_key.revoke")
  end
end
