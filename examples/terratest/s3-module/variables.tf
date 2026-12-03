variable "bucket_name" {
  description = "Unique S3 bucket name used by the test."
  type        = string
}

variable "aws_region" {
  description = "AWS-compatible region exposed by Nimbus."
  type        = string
  default     = "us-east-1"
}

variable "nimbus_aws_endpoint" {
  description = "Nimbus AWS endpoint exported by the test environment."
  type        = string
}
