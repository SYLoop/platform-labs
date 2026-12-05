# ubuntu-base, AWS variant (amazon-ebs builder -> AMI). VALIDATE-CLEAN ONLY:
# never run live by the builder; see ../../CLOUD-BUILDS.md. Authentication
# comes from the operator's own AWS session (aws sso login / aws login); no
# credentials in this file.

packer {
  required_version = ">= 1.11.0"
  required_plugins {
    amazon = {
      source  = "github.com/hashicorp/amazon"
      version = "~> 1.3"
    }
    ansible = {
      source  = "github.com/hashicorp/ansible"
      version = "~> 1.1"
    }
  }
}

variable "region" {
  type    = string
  default = "ca-central-1"
}

variable "instance_type" {
  type    = string
  default = "t3.small"
}

variable "image_version" {
  type    = string
  default = "0.0.local"
}

source "amazon-ebs" "ubuntu" {
  region        = var.region
  instance_type = var.instance_type
  ssh_username  = "ubuntu"
  ami_name      = "ubuntu-base-${var.image_version}"

  source_ami_filter {
    filters = {
      name                = "ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-amd64-server-*"
      root-device-type    = "ebs"
      virtualization-type = "hvm"
    }
    owners      = ["099720109477"] # Canonical
    most_recent = true
  }

  imds_support = "v2.0"
  metadata_options {
    http_tokens                 = "required"
    http_endpoint               = "enabled"
    http_put_response_hop_limit = 1
  }

  launch_block_device_mappings {
    device_name           = "/dev/sda1"
    volume_size           = 12
    volume_type           = "gp3"
    encrypted             = true
    delete_on_termination = true
  }

  tags = {
    Name    = "ubuntu-base"
    Version = var.image_version
    Project = "golden-image-factory"
  }
}

build {
  name    = "ubuntu-base-aws"
  sources = ["source.amazon-ebs.ubuntu"]

  provisioner "shell" {
    execute_command = "sudo -E bash '{{ .Path }}'"
    script          = "${abspath(path.root)}/../ubuntu/scripts/bootstrap.sh"
  }

  provisioner "ansible" {
    playbook_file    = "${abspath(path.root)}/../../ansible/playbooks/linux-baseline.yml"
    user             = "ubuntu"
    use_proxy        = false
    extra_arguments  = ["--extra-vars", "{\"linux_baseline_admin_users\": [\"ubuntu\"]}"]
    ansible_env_vars = ["ANSIBLE_CONFIG=${abspath(path.root)}/../../ansible/ansible.cfg"]
  }

  provisioner "shell" {
    execute_command = "sudo -E bash '{{ .Path }}'"
    script          = "${abspath(path.root)}/../ubuntu/scripts/cleanup.sh"
  }

  post-processor "manifest" {
    output = "packer-manifest-ubuntu-aws.json"
  }
}
