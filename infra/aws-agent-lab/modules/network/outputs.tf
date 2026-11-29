output "vpc_id" {
  description = "Lab VPC id."
  # TODO: value = aws_vpc.lab.id once the VPC resource lands.
  value = null
}

output "public_subnet_ids" {
  description = "Public subnet ids, one per AZ."
  # TODO: value = aws_subnet.public[*].id once the subnets land.
  value = []
}
