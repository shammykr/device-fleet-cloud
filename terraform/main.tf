terraform {
  required_version = ">= 1.5"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.0"
    }
  }
}

# Points at LocalStack, which accepts any credentials.
provider "aws" {
  region                      = var.region
  access_key                  = "test"
  secret_key                  = "test"
  s3_use_path_style           = true
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true

  endpoints {
    dynamodb = var.endpoint
    s3       = var.endpoint
    sqs      = var.endpoint
  }
}

resource "aws_dynamodb_table" "device_settings" {
  name         = "device-settings"
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "device_id"

  attribute {
    name = "device_id"
    type = "S"
  }
}

resource "aws_sqs_queue" "snapshots" {
  name = "snapshots"
  # Must exceed the time a worker needs for one received batch.
  visibility_timeout_seconds = 60
  message_retention_seconds  = 86400
}

resource "aws_s3_bucket" "snapshots" {
  bucket        = "device-snapshots"
  force_destroy = true
}
