# network — NAT-free VPC for the agent lab.
#
# Design rule (docs/aws-agent-lab-architecture.md): NO NAT gateways.
# A NAT gateway is ~$32/mo each plus per-GB processing and survives
# cluster teardowns if the VPC isn't deleted. Drill VPCs use public
# subnets + an internet gateway; VPC endpoints are the escape hatch
# for drills that specifically practise private-subnet patterns.
#
# STATUS: SKELETON — resource outlines only, all TODO.

# TODO: aws_vpc.lab — var.vpc_cidr, DNS hostnames on (EKS requirement).
# TODO: aws_internet_gateway.lab
# TODO: aws_subnet.public — map_public_ip_on_launch = true. AZ count:
#   var.single_az ? 1 : one per AZ in var.region (drills are single-AZ
#   biased to avoid cross-AZ transfer charges).
# TODO: aws_route_table.public — 0.0.0.0/0 via the IGW; associate all public subnets.
#
# TODO (only when var.enable_vpc_endpoints):
#   Gateway endpoints FIRST (free): aws_vpc_endpoint.s3,
#   aws_vpc_endpoint.dynamodb.
#   Interface endpoints ONLY if the drill needs them (hourly per AZ):
#   ecr_api / ecr_dkr, sts, logs — plus the endpoint security group.
#   Still no NAT, in all cases.
#
# TODO: aws_security_group defaults for EKS node traffic live in
# modules/compute with the cluster; this module exports only the VPC
# and subnets.
