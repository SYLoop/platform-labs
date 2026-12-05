# Spark job image for the batch layer: official Apache Spark (Hadoop 3.4.1 client) plus the
# matching hadoop-aws connector and AWS SDK v2 bundle for s3a:// on the shared MinIO.
FROM apache/spark:4.0.1-python3
USER root
ADD --chmod=644 https://repo1.maven.org/maven2/org/apache/hadoop/hadoop-aws/3.4.1/hadoop-aws-3.4.1.jar /opt/spark/jars/
ADD --chmod=644 https://repo1.maven.org/maven2/software/amazon/awssdk/bundle/2.24.6/bundle-2.24.6.jar /opt/spark/jars/
COPY jobs /opt/rtdp/jobs
USER spark
