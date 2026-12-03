# Kafka Connect with the Debezium PostgreSQL connector, the Apicurio
# Avro converters (both in the upstream image) and the Debezium
# OpenLineage integration, so the connector itself reports
# postgres table -> kafka topic lineage to Marquez.
FROM quay.io/debezium/connect:3.7.1.Final

ARG OPENLINEAGE_CORE_VERSION=3.7.1.Final
ARG OPENLINEAGE_CORE_SHA256=16e3fc228d145927eb250583c8fcabff6e35be29b059d09ac607dd8ceac031a0

USER root
RUN set -eu; \
    url="https://repo1.maven.org/maven2/io/debezium/debezium-openlineage-core/${OPENLINEAGE_CORE_VERSION}/debezium-openlineage-core-${OPENLINEAGE_CORE_VERSION}-libs.tar.gz"; \
    curl -fsSL -o /tmp/ol.tgz "$url"; \
    echo "${OPENLINEAGE_CORE_SHA256}  /tmp/ol.tgz" | sha256sum -c -; \
    tar -xzf /tmp/ol.tgz -C /tmp; \
    cp /tmp/debezium-openlineage-core/*.jar /kafka/connect/debezium-connector-postgres/; \
    rm -rf /tmp/ol.tgz /tmp/debezium-openlineage-core
COPY openlineage.yml /kafka/openlineage.yml
USER kafka
