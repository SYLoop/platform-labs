module Api
  module V1
    # Admin only. The token is returned once, at creation; it cannot be read back.
    class ApiKeysController < BaseController
      before_action { require_scope!("admin") }

      def index
        render json: ApiKey.order(:id).map { |key| serialize(key) }
      end

      def create
        key, token = ApiKey.issue!(name: params.require(:name), scope: params.require(:scope),
                                   actor: current_key, reason:)
        render json: serialize(key).merge(token:), status: :created
      end

      def revoke
        key = ApiKey.find(params[:id]).revoke!(actor: current_key, reason:)
        render json: serialize(key)
      end

      private

      def serialize(key)
        {id: key.id, name: key.name, scope: key.scope, created_at: key.created_at, revoked_at: key.revoked_at}
      end
    end
  end
end
