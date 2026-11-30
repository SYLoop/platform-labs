# network — NAT-free VPC for the agent lab.
#
# Design rule (docs/aws-agent-lab-architecture.md): NO NAT gateways.
# A NAT gateway is ~$32/mo each plus per-GB processing and survives
# cluster teardowns if the VPC isn't deleted. Drill VPCs use public
# subnets + an internet gateway; VPC endpoints are the escape hatch
# for drills that specifically practise private-subnet patterns.

data "aws_availability_zones" "available" {
  state = "available"
}

locals {
  azs = var.single_az ? slice(data.aws_availability_zones.available.names, 0, 1) : data.aws_availability_zones.available.names
}

resource "aws_vpc" "lab" {
  cidr_block           = var.vpc_cidr
  enable_dns_support   = true
  enable_dns_hostnames = true # EKS requirement

  tags = {
    Name = "agent-lab-${var.environment}"
  }
}

resource "aws_internet_gateway" "lab" {
  vpc_id = aws_vpc.lab.id

  tags = {
    Name = "agent-lab-${var.environment}"
  }
}

resource "aws_subnet" "public" {
  count = length(local.azs)

  vpc_id                  = aws_vpc.lab.id
  cidr_block              = cidrsubnet(var.vpc_cidr, 8, count.index)
  availability_zone       = local.azs[count.index]
  map_public_ip_on_launch = true

  tags = {
    Name = "agent-lab-${var.environment}-public-${local.azs[count.index]}"
  }
}

resource "aws_route_table" "public" {
  vpc_id = aws_vpc.lab.id

  tags = {
    Name = "agent-lab-${var.environment}-public"
  }
}

resource "aws_route" "public_internet" {
  route_table_id         = aws_route_table.public.id
  destination_cidr_block = "0.0.0.0/0"
  gateway_id             = aws_internet_gateway.lab.id
}

resource "aws_route_table_association" "public" {
  count = length(aws_subnet.public)

  subnet_id      = aws_subnet.public[count.index].id
  route_table_id = aws_route_table.public.id
}

# ---------------------------------------------------------------------
# VPC endpoints — only when var.enable_vpc_endpoints (private-subnet
# drills). Gateway endpoints first (free); interface endpoints bill
# hourly per AZ, so they exist only for drills that need them.
# Still no NAT, in all cases.
# ---------------------------------------------------------------------

resource "aws_vpc_endpoint" "s3" {
  count = var.enable_vpc_endpoints ? 1 : 0

  vpc_id            = aws_vpc.lab.id
  service_name      = "com.amazonaws.${var.region}.s3"
  vpc_endpoint_type = "Gateway"
  route_table_ids   = [aws_route_table.public.id]
}

resource "aws_vpc_endpoint" "dynamodb" {
  count = var.enable_vpc_endpoints ? 1 : 0

  vpc_id            = aws_vpc.lab.id
  service_name      = "com.amazonaws.${var.region}.dynamodb"
  vpc_endpoint_type = "Gateway"
  route_table_ids   = [aws_route_table.public.id]
}

resource "aws_security_group" "endpoints" {
  count = var.enable_vpc_endpoints ? 1 : 0

  name        = "agent-lab-${var.environment}-endpoints"
  description = "HTTPS from inside the lab VPC to interface endpoints"
  vpc_id      = aws_vpc.lab.id

  ingress {
    description = "HTTPS from the VPC"
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = [var.vpc_cidr]
  }
}

locals {
  interface_endpoint_services = var.enable_vpc_endpoints ? {
    ecr_api = "ecr.api"
    ecr_dkr = "ecr.dkr"
    sts     = "sts"
    logs    = "logs"
  } : {}
}

resource "aws_vpc_endpoint" "interface" {
  for_each = local.interface_endpoint_services

  vpc_id              = aws_vpc.lab.id
  service_name        = "com.amazonaws.${var.region}.${each.value}"
  vpc_endpoint_type   = "Interface"
  subnet_ids          = aws_subnet.public[*].id
  security_group_ids  = [aws_security_group.endpoints[0].id]
  private_dns_enabled = true
}
