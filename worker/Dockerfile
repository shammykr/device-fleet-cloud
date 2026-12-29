FROM python:3.11-slim

# OpenCV (an ultralytics dependency) needs these shared libraries.
RUN apt-get update \
    && apt-get install -y --no-install-recommends libgl1 libglib2.0-0 libxcb1 \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

# CPU-only PyTorch keeps the image free of CUDA libraries.
RUN pip install --no-cache-dir torch==2.16.0 torchvision==0.29.2 \
    --index-url https://download.pytorch.org/whl/cpu
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

# Bake the pretrained weights into the image so the worker starts offline.
ENV YOLO_CONFIG_DIR=/tmp
RUN python -c "from ultralytics import YOLO; YOLO('yolo11n.pt')" \
    && chmod -R a+rwX /tmp/Ultralytics

# Never install packages or call home at runtime.
ENV YOLO_AUTOINSTALL=false YOLO_OFFLINE=true

COPY *.py ./
USER 1000
CMD ["python", "-u", "main.py"]
