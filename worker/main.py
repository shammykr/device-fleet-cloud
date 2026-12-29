"""Consumes snapshot jobs from SQS, detects people and records events."""

import io
import json
import logging
import os
import signal

import boto3
import psycopg
from botocore.config import Config
from PIL import Image

from detector import PersonDetector
from store import EventStore

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
log = logging.getLogger("worker")


class Worker:
    def __init__(self) -> None:
        # Path-style addressing is needed for LocalStack, which has no bucket DNS.
        style = "path" if os.getenv("AWS_ENDPOINT_URL") else "auto"
        self._s3 = boto3.client("s3", config=Config(s3={"addressing_style": style}))
        self._sqs = boto3.client("sqs")
        self._queue_url = self._sqs.get_queue_url(
            QueueName=os.getenv("SNAPSHOT_QUEUE", "snapshots")
        )["QueueUrl"]
        self._store = EventStore(
            os.getenv("DATABASE_URL", "postgres://fleet:fleet@localhost:5432/fleet")
        )
        self._detector = PersonDetector()
        self._running = True

    def stop(self, *_) -> None:
        self._running = False

    def run(self) -> None:
        log.info("waiting for snapshots")
        while self._running:
            response = self._sqs.receive_message(
                QueueUrl=self._queue_url, MaxNumberOfMessages=5, WaitTimeSeconds=10
            )
            for message in response.get("Messages", []):
                self._handle(message)

    def _handle(self, message: dict) -> None:
        """Process a message, deleting it only once its event is stored.

        On failure the message is left alone and SQS redelivers it after the
        visibility timeout.
        """
        try:
            self._process(json.loads(message["Body"]))
        except psycopg.OperationalError:
            raise  # connection lost: exit and let Kubernetes restart the worker
        except Exception:
            log.exception("message %s failed, will be redelivered", message["MessageId"])
            return
        self._sqs.delete_message(
            QueueUrl=self._queue_url, ReceiptHandle=message["ReceiptHandle"]
        )

    def _process(self, job: dict) -> None:
        snapshot_id = job["snapshot_id"]
        if self._store.exists(snapshot_id):
            log.info("snapshot %s already processed, skipping duplicate", snapshot_id)
            return

        data = self._s3.get_object(Bucket=job["bucket"], Key=job["key"])["Body"].read()
        try:
            image = Image.open(io.BytesIO(data)).convert("RGB")
        except (OSError, Image.DecompressionBombError) as err:
            log.error("snapshot %s is not a readable image, dropping: %s", snapshot_id, err)
            return  # retrying cannot fix a corrupt image

        detections = self._detector.detect(image)
        if self._store.add(job, detections):
            log.info("snapshot %s from %s: %d person(s)", snapshot_id, job["device_id"], len(detections))
        else:
            log.info("snapshot %s was stored by another worker", snapshot_id)


if __name__ == "__main__":
    worker = Worker()
    signal.signal(signal.SIGTERM, worker.stop)
    signal.signal(signal.SIGINT, worker.stop)
    worker.run()
