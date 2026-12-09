module Api
  module V1
    class CatalogVersionsController < BaseController
      before_action(only: %i[create republish]) { require_scope!("manage") }

      def index
        render json: CatalogVersion.order(:id).map { |version| summary(version) }
      end

      def show
        render json: detail(CatalogVersion.find(params[:id]))
      end

      def latest
        version = CatalogVersion.latest
        return render_error(404, "not_found", "no catalog version is published yet") unless version

        render json: detail(version)
      end

      def create
        version = CatalogVersion.publish!(actor: current_key, reason:, confirm_breaking: confirm_breaking?)
        render json: detail(version), status: :created
      end

      def republish
        version = CatalogVersion.find(params[:id]).republish!(actor: current_key, reason:,
                                                              confirm_breaking: confirm_breaking?)
        render json: detail(version), status: :created
      end

      private

      def summary(version)
        {id: version.id, sha256: version.sha256, reason: version.reason, actor: version.actor,
         source_version_id: version.source_version_id, breaking_changes: version.breaking_changes,
         created_at: version.created_at}
      end

      def detail(version)
        summary(version).merge(document: version.document)
      end
    end
  end
end
