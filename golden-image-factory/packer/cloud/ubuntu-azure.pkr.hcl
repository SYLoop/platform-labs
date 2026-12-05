# ubuntu-base, Azure variant (azure-arm builder -> managed image + optional
# Azure Compute Gallery version). VALIDATE-CLEAN ONLY: never run live by the
# builder; see ../../CLOUD-BUILDS.md. Authentication comes from the operator's
# own `az login` session (use_azure_cli_auth); no credentials in this file.

packer {
  required_version = ">= 1.11.0"
  required_plugins {
    azure = {
      source  = "github.com/hashicorp/azure"
      version = "~> 2.3"
    }
    ansible = {
      source  = "github.com/hashicorp/ansible"
      version = "~> 1.1"
    }
  }
}

variable "subscription_id" {
  type        = string
  description = "Target subscription (from the operator's az login)."
  default     = "00000000-0000-0000-0000-000000000000"
}

variable "resource_group" {
  type    = string
  default = "rg-golden-images"
}

variable "location" {
  type    = string
  default = "canadacentral"
}

variable "vm_size" {
  type    = string
  default = "Standard_B2s"
}

variable "image_version" {
  type    = string
  default = "0.0.local"
}

source "azure-arm" "ubuntu" {
  use_azure_cli_auth = true
  subscription_id    = var.subscription_id

  os_type         = "Linux"
  image_publisher = "Canonical"
  image_offer     = "ubuntu-24_04-lts"
  image_sku       = "server"
  location        = var.location
  vm_size         = var.vm_size

  managed_image_name                = "ubuntu-base-${replace(var.image_version, ".", "-")}"
  managed_image_resource_group_name = var.resource_group

  azure_tags = {
    image   = "ubuntu-base"
    version = var.image_version
    project = "golden-image-factory"
  }
}

build {
  name    = "ubuntu-base-azure"
  sources = ["source.azure-arm.ubuntu"]

  provisioner "shell" {
    execute_command = "sudo -E bash '{{ .Path }}'"
    script          = "${abspath(path.root)}/../ubuntu/scripts/bootstrap.sh"
  }

  provisioner "ansible" {
    playbook_file    = "${abspath(path.root)}/../../ansible/playbooks/linux-baseline.yml"
    user             = "packer"
    use_proxy        = false
    extra_arguments  = ["--extra-vars", "{\"linux_baseline_admin_users\": [\"packer\"]}"]
    ansible_env_vars = ["ANSIBLE_CONFIG=${abspath(path.root)}/../../ansible/ansible.cfg"]
  }

  # Azure generalization: waagent deprovision instead of the QEMU cleanup script.
  provisioner "shell" {
    execute_command = "sudo -E bash '{{ .Path }}'"
    inline          = ["/usr/sbin/waagent -force -deprovision+user && export HISTSIZE=0 && sync"]
  }

  post-processor "manifest" {
    output = "packer-manifest-ubuntu-azure.json"
  }
}
