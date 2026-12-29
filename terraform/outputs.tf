output "settings_table" {
  value = aws_dynamodb_table.device_settings.name
}

output "snapshot_queue" {
  value = aws_sqs_queue.snapshots.name
}

output "snapshot_bucket" {
  value = aws_s3_bucket.snapshots.bucket
}
