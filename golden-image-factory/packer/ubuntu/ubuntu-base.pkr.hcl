# ubuntu-base: Ubuntu Server 24.04 LTS, unattended (autoinstall) QEMU build.
# Build: make ubuntu   (see ../../README.md)

packer {
  required_version = ">= 1.11.0"
  required_plugins {
    qemu = {
      source  = "github.com/hashicorp/qemu"
      version = "~> 1.1"
    }
    ansible = {
      source  = "github.com/hashicorp/ansible"
      version = "~> 1.1"
    }
  }
}

variable "iso_urls" {
  type        = list(string)
  description = "Local copy first, the official mirror as fallback."
  default = [
    "iso/ubuntu-24.04.5-live-server-amd64.iso",
    "https://releases.ubuntu.com/24.04/ubuntu-24.04.5-live-server-amd64.iso",
  ]
}

variable "iso_checksum" {
  type    = string
  default = "sha256:97f3d7ffb032c3eb3b23d2c8be9cc76e60c2c1f2c0146ba5ba9fe01cafae0fd8"
}

variable "image_version" {
  type        = string
  description = "<UTC date>.<pipeline build number>, set by scripts/build-image.sh."
  default     = "0.0.local"
}

variable "output_root" {
  type        = string
  description = "Set by scripts/build-image.sh from GIF_OUTPUT_ROOT (outside the project tree)."
  default     = "../golden-image-output"
}

variable "ssh_private_key_file" {
  type    = string
  default = ".secrets/build_ed25519"
}

variable "ssh_public_key_file" {
  type    = string
  default = ".secrets/build_ed25519.pub"
}

variable "cpus" {
  type    = number
  default = 4
}

variable "memory" {
  type    = number
  default = 3072
}

variable "disk_size" {
  type    = string
  default = "12G"
}

variable "accelerator" {
  type    = string
  default = "kvm"
}

variable "provisioner" {
  type        = string
  description = "ansible (default) or shell (the bootstrap-only build used to prove the build path)."
  default     = "ansible"
  validation {
    condition     = contains(["ansible", "shell"], var.provisioner)
    error_message = "The provisioner must be ansible or shell."
  }
}

locals {
  vm_name = "ubuntu-base-${var.image_version}"
}

source "qemu" "ubuntu" {
  iso_urls     = var.iso_urls
  iso_checksum = var.iso_checksum

  vm_name          = "${local.vm_name}.qcow2"
  output_directory = "${var.output_root}/${local.vm_name}"
  format           = "qcow2"
  disk_size        = var.disk_size
  disk_interface   = "virtio"
  disk_compression = true
  net_device       = "virtio-net"
  accelerator      = var.accelerator
  cpus             = var.cpus
  memory           = var.memory
  headless         = true

  # NoCloud seed on a second CD; the autoinstall user-data carries the
  # build-time public key, so the image never has a password login.
  cd_label = "cidata"
  cd_content = {
    "meta-data" = ""
    "user-data" = templatefile("${abspath(path.root)}/http/user-data.pkrtpl", {
      ssh_public_key = trimspace(file(abspath(var.ssh_public_key_file)))
    })
  }

  boot_wait = "5s"
  boot_command = [
    "e<wait>",
    "<down><down><down><end>",
    " autoinstall ds=nocloud",
    "<f10>",
  ]

  communicator           = "ssh"
  ssh_username           = "packer"
  ssh_private_key_file   = var.ssh_private_key_file
  ssh_timeout            = "60m"
  ssh_handshake_attempts = 200
  shutdown_command       = "sudo systemctl poweroff"
}

build {
  name    = "ubuntu-base"
  sources = ["source.qemu.ubuntu"]

  provisioner "shell" {
    execute_command = "sudo -E bash '{{ .Path }}'"
    script          = "${abspath(path.root)}/scripts/bootstrap.sh"
  }

  dynamic "provisioner" {
    for_each = var.provisioner == "ansible" ? [1] : []
    labels   = ["ansible"]
    content {
      playbook_file = "${abspath(path.root)}/../../ansible/playbooks/linux-baseline.yml"
      user          = "packer"
      use_proxy     = false
      extra_arguments = [
        "--extra-vars", "{\"linux_baseline_admin_users\": [\"packer\"]}",
        "--extra-vars", "ansible_python_interpreter=/usr/bin/python3",
      ]
      ansible_env_vars = ["ANSIBLE_CONFIG=${abspath(path.root)}/../../ansible/ansible.cfg"]
    }
  }

  provisioner "shell" {
    execute_command = "sudo -E bash '{{ .Path }}'"
    script          = "${abspath(path.root)}/scripts/cleanup.sh"
  }

  post-processor "manifest" {
    output     = "${var.output_root}/packer-manifest-ubuntu.json"
    strip_path = false
    custom_data = {
      image_version = var.image_version
      provisioner   = var.provisioner
    }
  }
}
