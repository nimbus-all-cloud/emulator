module "eks" {
  source  = "terraform-aws-modules/eks/aws"
  version = "~> 21.0"

  name               = "nimbus-test"
  kubernetes_version = "1.33"

  # Optional
  endpoint_public_access = true

  # Optional: Adds the current caller identity as an administrator via cluster access entry
  enable_cluster_creator_admin_permissions = false

  compute_config = {
    enabled    = true
    node_pools = ["general-purpose"]
  }

  vpc_id     = module.vpc.default_vpc_id
  subnet_ids = toset(var.private_subnet_cidr)

  tags = {
    Environment = "dev"
    Terraform   = "true"
  }

  depends_on = [ module.vpc ]

}
