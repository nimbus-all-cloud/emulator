variable "iam_username" {
  description = "Name of the environment"
  default     = "nimbus-user"
  type        = string
}

variable "region" {
  description = "AWS region to deploy resources in"
  default     = "eu-west-1"
  type        = string
}

variable "bucket_name" {
  default = "nimbus-tf-state"
  type    = string
}

variable "bucket_acl" {
  default = "private"
  type    = string
}

variable "bucket_region" {
  default = "eu-west-1"
  type    = string
}

variable "vpc_name" {
  default = "nimbus-vpc-1"
  type    = string
}

variable "vpc_cidr" {
  default = "10.0.0.0/16"
  type    = string
}

variable "azs" {
  default = ["eu-west-1a", "eu-west-1b", "eu-west-1c"]
  type    = list(string)

}

variable "public_subnet_cidr" {
  default = ["10.0.1.0/24", "10.0.2.0/24", "10.0.3.0/24"]
  type    = list(string)
}

variable "private_subnet_cidr" {
  default = ["10.0.101.0/24", "10.0.102.0/24", "10.0.103.0/24"]
  type    = list(string)
}

variable "nat_gateway" {
  default = true
  type    = bool
}

variable "vpn_gateway" {
  default = false
  type    = bool
}

variable "tags" {
  description = "Tags to apply to all resources"
  default = {
    "ManagedBy" = "Nimbus"
  }
  type = map(string)
}
