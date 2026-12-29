"""Person detection with the pretrained YOLO nano model."""

from PIL import Image
from ultralytics import YOLO

PERSON_CLASS = 0  # COCO class index
MIN_CONFIDENCE = 0.4


class PersonDetector:
    def __init__(self, weights: str = "yolo11n.pt"):
        self._model = YOLO(weights)

    def detect(self, image: Image.Image) -> list[dict]:
        """Return one {confidence, box} per person; box is [x1, y1, x2, y2] in pixels."""
        result = self._model.predict(
            image, classes=[PERSON_CLASS], conf=MIN_CONFIDENCE, device="cpu", verbose=False
        )[0]
        return [
            {
                "confidence": round(float(box.conf), 3),
                "box": [round(v, 1) for v in box.xyxy[0].tolist()],
            }
            for box in result.boxes
        ]
