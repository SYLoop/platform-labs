# Flink job image: the shaded job jar on top of the official Flink image, with the
# S3 filesystem plugin enabled for checkpoints/savepoints on MinIO.
FROM maven:3.9-eclipse-temurin-17 AS build
WORKDIR /src
COPY pom.xml .
RUN mvn -q -B dependency:go-offline
COPY src ./src
RUN mvn -q -B package -DskipTests

FROM flink:2.2.1-java17
RUN mkdir -p /opt/flink/plugins/s3-fs-hadoop /opt/flink/usrlib \
 && cp /opt/flink/opt/flink-s3-fs-hadoop-*.jar /opt/flink/plugins/s3-fs-hadoop/
COPY --from=build /src/target/rtdp-stream.jar /opt/flink/usrlib/rtdp-stream.jar
