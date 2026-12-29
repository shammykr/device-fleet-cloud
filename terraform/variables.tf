variable "region" {
  type    = string
  default = "us-east-1"
}

variable "endpoint" {
  description = "LocalStack endpoint, as seen from where Terraform runs"
  type        = string
  default     = "http://localhost:4566"
}
