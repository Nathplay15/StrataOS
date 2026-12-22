# StrataOS local detection: finds people and vehicles in one camera picture.
# Run by the daemon as a sandboxed, low-priority process for each movement
# of a camera (backend/internal/detect): the JPEG on stdin, one label per
# line on stdout, the most likely first (nothing when only background was
# seen). The model is YOLOX-S (Megvii, Apache 2.0) from the OpenCV Zoo,
# 8-bit, run by ONNX Runtime on the processor. It never reads other files
# than its model, never writes, never opens the network, and does not
# recognize faces or people: it only says "person", "car"...
import io
import sys

import numpy as np
from PIL import Image
import onnxruntime as ort

MODEL = sys.argv[1] if len(sys.argv) > 1 else "/usr/local/lib/strata/detect/models/object_detection_yolox_2022nov_int8.onnx"
THREADS = int(sys.argv[2]) if len(sys.argv) > 2 else 2
SIZE = 640
STRIDES = (8, 16, 32)
MIN_SCORE = 0.45

# The COCO classes a surveillance camera cares about (index → label);
# the others (cups, chairs...) are ignored.
WANTED = {0: "person", 1: "bicycle", 2: "car", 3: "motorcycle", 5: "bus", 7: "truck",
          14: "bird", 15: "cat", 16: "dog", 17: "horse"}


def letterbox(img):
    """The picture scaled into a 640x640 grey square, BGR, CHW, float32."""
    w, h = img.size
    r = min(SIZE / w, SIZE / h)
    nw, nh = max(1, int(w * r)), max(1, int(h * r))
    small = img.resize((nw, nh), Image.BILINEAR)
    out = np.full((SIZE, SIZE, 3), 114.0, dtype=np.float32)
    out[:nh, :nw] = np.asarray(small, dtype=np.float32)[:, :, ::-1]
    return np.ascontiguousarray(out.transpose(2, 0, 1)[None])


def labels(scores):
    """Labels seen with enough confidence, best first, each once."""
    best = {}
    for idx, label in WANTED.items():
        s = float(scores[:, idx].max()) if scores.shape[0] else 0.0
        if s >= MIN_SCORE:
            best[label] = max(best.get(label, 0.0), s)
    return [k for k, _ in sorted(best.items(), key=lambda kv: -kv[1])]


def main():
    data = sys.stdin.buffer.read(32 << 20)
    img = Image.open(io.BytesIO(data))
    img.draft("RGB", (SIZE * 2, SIZE * 2))  # large JPEGs are decoded smaller
    img = img.convert("RGB")
    opts = ort.SessionOptions()
    opts.intra_op_num_threads = THREADS
    opts.inter_op_num_threads = 1
    opts.log_severity_level = 3
    sess = ort.InferenceSession(MODEL, sess_options=opts, providers=["CPUExecutionProvider"])
    x = letterbox(img)
    out = sess.run(None, {sess.get_inputs()[0].name: x})[0][0]  # (8400, 85)
    # Objectness times the class probability: the confidence of each class.
    scores = out[:, 4:5] * out[:, 5:]
    for label in labels(scores):
        print(label)


if __name__ == "__main__":
    main()
