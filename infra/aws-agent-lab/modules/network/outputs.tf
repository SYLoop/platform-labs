output "vpc_id" {
  description = "Lab VPC id."
  value       = aws_vpc.lab.id
}

output "public_subnet_ids" {
  description = "Public subnet ids, one per AZ."
  value       = aws_subnet.public[*].id
}
