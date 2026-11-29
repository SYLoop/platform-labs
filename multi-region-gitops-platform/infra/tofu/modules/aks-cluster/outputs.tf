output "cluster_id" {
  description = "AKS resource ID."
  value       = azurerm_kubernetes_cluster.this.id
}

output "cluster_name" {
  description = "AKS cluster name."
  value       = azurerm_kubernetes_cluster.this.name
}

output "resource_group_name" {
  description = "Resource group holding the cluster, VNet and workspace."
  value       = azurerm_resource_group.this.name
}

output "api_server_fqdn" {
  description = "API server FQDN (public or private) for the Argo CD cluster registration."
  value       = var.private_cluster_enabled ? azurerm_kubernetes_cluster.this.private_fqdn : azurerm_kubernetes_cluster.this.fqdn
}

output "oidc_issuer_url" {
  description = "OIDC issuer for workload identity federation."
  value       = azurerm_kubernetes_cluster.this.oidc_issuer_url
}

output "kubelet_identity_object_id" {
  description = "Kubelet identity (grant AcrPull on registries)."
  value       = azurerm_kubernetes_cluster.this.kubelet_identity[0].object_id
}

output "vnet_id" {
  description = "Cluster VNet ID (for cross-region peering)."
  value       = azurerm_virtual_network.this.id
}

output "region_label" {
  description = "Fleet region label to set on the Argo CD cluster Secret."
  value       = var.region_label
}
