# Bearer API-key auth, scope checks, and the mapping from domain errors to HTTP.
module Api
  module V1
    class BaseController < ApplicationController
      before_action :authenticate!

      # Rails tries the last rescue_from first, so the general Catalog::Error goes first.
      rescue_from Catalog::Error do |error|
        render_error(422, "catalog_error", error.message)
      end
      rescue_from Catalog::ReasonRequired do |error|
        render_error(422, "reason_required", error.message)
      end
      rescue_from Catalog::BreakingChangeError do |error|
        render_error(422, "breaking_change", error.message)
      end
      rescue_from ActiveRecord::ReadOnlyRecord do |error|
        render_error(409, "immutable", error.message)
      end
      rescue_from ActiveRecord::RecordInvalid do |error|
        render_error(422, "invalid", error.record.errors.full_messages.to_sentence)
      end
      rescue_from ActiveRecord::RecordNotFound do |error|
        render_error(404, "not_found", error.message)
      end

      private

      attr_reader :current_key

      def authenticate!
        token = request.authorization.to_s[/\ABearer\s+(\S+)\z/, 1]
        @current_key = ApiKey.authenticate(token)
        render_error(401, "unauthorized", "missing or revoked API key") unless current_key
      end

      def require_scope!(scope)
        render_error(403, "forbidden", "this key needs the #{scope} scope") unless current_key.allows?(scope)
      end

      # Every write carries a reason; the audit trail stores it.
      def reason
        params.require(:reason)
      end

      def confirm_breaking?
        ActiveModel::Type::Boolean.new.cast(params[:confirm_breaking]) || false
      end

      def render_error(status, code, message)
        render json: {error: {code:, message:}}, status:
      end
    end
  end
end
