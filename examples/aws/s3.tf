module "s3_bucket" {
  source = "terraform-aws-modules/s3-bucket/aws"

      count = 0
  bucket = var.bucket_name
  acl    =  var.bucket_acl

  control_object_ownership = true
  object_ownership         = "ObjectWriter"

  versioning = {
    enabled = true
  }
}
