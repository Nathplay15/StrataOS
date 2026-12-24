# StrataOS local detection: finds people and vehicles in one camera picture,
# and, only when asked, the faces of the people found.
# Run by the daemon as a sandboxed, low-priority process for each movement
# of a camera (backend/internal/detect): the JPEG on stdin, one line per
# object on stdout, the most likely first (nothing when only background was
# seen):
#
#   person 0.873 0.412 0.205 0.180 0.640      label score x y w h
#   face 0.912 0.470 0.230 0.050 0.071 <b64>  only with a faces folder
#
# Boxes are fractions of the picture; the face embedding (SFace, 128 values)
# is L2-normalized, quantized to int8 (x 127) and base64-encoded.
# The objects model is YOLOX-S (Megvii, Apache 2.0) from the OpenCV Zoo,
# 8-bit; the faces models are YuNet (MIT) and SFace (Apache 2.0), also from
# the OpenCV Zoo. All run by ONNX Runtime on the processor. The worker never
# reads other files than its models, never writes, never opens the network.
# Arguments: model, threads, and the faces models folder (optional).
import base64
import io
import os
import sys

import numpy as np
from PIL import Image
import onnxruntime as ort

Image.MAX_IMAGE_PIXELS = 80_000_000
MODEL = sys.argv[1] if len(sys.argv) > 1 else "/usr/local/lib/strata/detect/models/object_detection_yolox_2022nov_int8.onnx"
THREADS = int(sys.argv[2]) if len(sys.argv) > 2 else 2
FACES = sys.argv[3] if len(sys.argv) > 3 else ""
SIZE = 640
STRIDES = (8, 16, 32)
MIN_SCORE = 0.45
NMS = 0.45
MAX_OBJECTS = 20
MAX_PEOPLE_FOR_FACES = 4

# The COCO classes a surveillance camera cares about (index → label);
# the others (cups, chairs...) are ignored.
WANTED = {0: "person", 1: "bicycle", 2: "car", 3: "motorcycle", 5: "bus", 7: "truck",
          14: "bird", 15: "cat", 16: "dog", 17: "horse"}


def session(path):
    opts = ort.SessionOptions()
    opts.intra_op_num_threads = max(1, THREADS)
    opts.inter_op_num_threads = 1
    opts.log_severity_level = 3
    return ort.InferenceSession(path, sess_options=opts, providers=["CPUExecutionProvider"])


def nms(boxes, scores, thr):
    """Indexes kept by non-maximum suppression; boxes are x, y, w, h."""
    order = scores.argsort()[::-1]
    keep = []
    while order.size:
        i = order[0]
        keep.append(i)
        x1 = np.maximum(boxes[i, 0], boxes[order[1:], 0])
        y1 = np.maximum(boxes[i, 1], boxes[order[1:], 1])
        x2 = np.minimum(boxes[i, 0] + boxes[i, 2], boxes[order[1:], 0] + boxes[order[1:], 2])
        y2 = np.minimum(boxes[i, 1] + boxes[i, 3], boxes[order[1:], 1] + boxes[order[1:], 3])
        inter = np.maximum(0, x2 - x1) * np.maximum(0, y2 - y1)
        union = boxes[i, 2] * boxes[i, 3] + boxes[order[1:], 2] * boxes[order[1:], 3] - inter
        order = order[1:][inter / np.maximum(union, 1e-6) <= thr]
    return keep


# ---- Objects: YOLOX-S ----

def letterbox(img):
    """The picture scaled into a 640x640 grey square, BGR, CHW, float32, and the scale."""
    w, h = img.size
    r = min(SIZE / w, SIZE / h)
    nw, nh = max(1, int(w * r)), max(1, int(h * r))
    small = img.resize((nw, nh), Image.BILINEAR)
    out = np.full((SIZE, SIZE, 3), 114.0, dtype=np.float32)
    out[:nh, :nw] = np.asarray(small, dtype=np.float32)[:, :, ::-1]
    return np.ascontiguousarray(out.transpose(2, 0, 1)[None]), r


def grids():
    g, s = [], []
    for stride in STRIDES:
        n = SIZE // stride
        xv, yv = np.meshgrid(np.arange(n), np.arange(n))
        g.append(np.stack((xv, yv), 2).reshape(-1, 2))
        s.append(np.full((n * n, 1), stride))
    return np.concatenate(g).astype(np.float32), np.concatenate(s).astype(np.float32)


def objects(img):
    """[(label, score, (x, y, w, h) in pixels)], best first."""
    x, r = letterbox(img)
    sess = session_cached(MODEL)
    out = sess.run(None, {sess.get_inputs()[0].name: x})[0][0]  # (8400, 85)
    grid, stride = grids()
    if out.shape[0] != grid.shape[0]:
        return []
    xy = (out[:, :2] + grid) * stride
    wh = np.exp(np.clip(out[:, 2:4], -10, 10)) * stride
    boxes = np.concatenate([xy - wh / 2, wh], 1) / r
    # Objectness times the class probability: the confidence of each class.
    scores = out[:, 4:5] * out[:, 5:]
    found = []
    for idx, label in WANTED.items():
        sc = scores[:, idx]
        sel = np.where(sc >= MIN_SCORE)[0]
        if not sel.size:
            continue
        for k in nms(boxes[sel], sc[sel], NMS):
            found.append((label, float(sc[sel][k]), boxes[sel][k]))
    found.sort(key=lambda o: -o[1])
    return found[:MAX_OBJECTS]


_sessions = {}


def session_cached(path):
    if path not in _sessions:
        _sessions[path] = session(path)
    return _sessions[path]


# ---- Faces: YuNet (detection, 5 landmarks) and SFace (128-d embedding) ----

DET_SIZE = 640
REF = np.array([[38.2946, 51.6963], [73.5318, 51.5014], [56.0252, 71.7366], [41.5493, 92.3655], [70.7299, 92.2041]], dtype=np.float64)
YUNET = "face_detection_yunet_2023mar.onnx"
SFACE = "face_recognition_sface_2021dec.onnx"


def find_faces(img, min_score=0.75):
    """[(box x y w h, score, 5x2 landmarks)] in pixels of img."""
    w, h = img.size
    scale = DET_SIZE / max(w, h)
    sw, sh = max(1, round(w * scale)), max(1, round(h * scale))
    canvas = Image.new("RGB", (DET_SIZE, DET_SIZE))
    canvas.paste(img.resize((sw, sh), Image.BILINEAR), (0, 0))
    x = np.asarray(canvas, dtype=np.float32)[:, :, ::-1].transpose(2, 0, 1)[None]  # BGR, 0-255
    sess = session_cached(os.path.join(FACES, YUNET))
    out = dict(zip([o.name for o in sess.get_outputs()], sess.run(None, {"input": np.ascontiguousarray(x)})))
    boxes, scores, kps = [], [], []
    for s in (8, 16, 32):
        cols = DET_SIZE // s
        cls = out["cls_%d" % s][0, :, 0]
        obj = out["obj_%d" % s][0, :, 0]
        score = np.sqrt(np.clip(cls, 0, 1) * np.clip(obj, 0, 1))
        idx = np.where(score >= min_score)[0]
        if not idx.size:
            continue
        r, c = idx // cols, idx % cols
        b = out["bbox_%d" % s][0, idx]
        k = out["kps_%d" % s][0, idx]
        cx, cy = (c + b[:, 0]) * s, (r + b[:, 1]) * s
        bw, bh = np.exp(b[:, 2]) * s, np.exp(b[:, 3]) * s
        boxes.append(np.stack([cx - bw / 2, cy - bh / 2, bw, bh], 1))
        scores.append(score[idx])
        pts = np.empty((idx.size, 10), dtype=np.float32)
        pts[:, 0::2] = (k[:, 0::2] + c[:, None]) * s
        pts[:, 1::2] = (k[:, 1::2] + r[:, None]) * s
        kps.append(pts)
    if not boxes:
        return []
    boxes, scores, kps = np.concatenate(boxes) / scale, np.concatenate(scores), np.concatenate(kps) / scale
    return [(boxes[i], float(scores[i]), kps[i].reshape(5, 2)) for i in nms(boxes, scores, 0.3)[:10]]


def similarity(src, dst):
    """Least-squares similarity transform (Umeyama) mapping src points to dst."""
    n = src.shape[0]
    ms, md = src.mean(0), dst.mean(0)
    s, d = src - ms, dst - md
    cov = d.T @ s / n
    u, sig, vt = np.linalg.svd(cov)
    e = np.eye(2)
    if np.linalg.det(u) * np.linalg.det(vt) < 0:
        e[1, 1] = -1
    r = u @ e @ vt
    scale = np.trace(np.diag(sig) @ e) / s.var(0).sum()
    m = np.eye(3)
    m[:2, :2] = scale * r
    m[:2, 2] = md - scale * r @ ms
    return m


def embed_face(img, pts):
    inv = np.linalg.inv(similarity(pts.astype(np.float64), REF))  # 112x112 -> picture
    crop = img.transform((112, 112), Image.AFFINE, data=tuple(inv[:2].reshape(-1)), resample=Image.BILINEAR)
    x = np.asarray(crop, dtype=np.float32).transpose(2, 0, 1)[None]  # RGB, 0-255
    return session_cached(os.path.join(FACES, SFACE)).run(None, {"data": np.ascontiguousarray(x)})[0]


def q8(v):
    v = np.asarray(v, dtype=np.float32).reshape(-1)
    n = np.linalg.norm(v)
    if n > 0:
        v = v / n
    return base64.b64encode(np.clip(np.round(v * 127), -127, 127).astype(np.int8).tobytes()).decode()


def faces_of(img, people):
    """Faces looked for in the upper part of each person (a face is small in a
    camera picture: the crop gives YuNet more pixels), then deduplicated."""
    w, h = img.size
    found = []
    for _, _, (px, py, pw, ph) in people[:MAX_PEOPLE_FOR_FACES]:
        x0, y0 = max(0, int(px - pw * 0.1)), max(0, int(py - ph * 0.05))
        x1, y1 = min(w, int(px + pw * 1.1)), min(h, int(py + ph * 0.6))
        if x1 - x0 < 16 or y1 - y0 < 16:
            continue
        crop = img.crop((x0, y0, x1, y1))
        for box, score, pts in find_faces(crop):
            box = box + np.array([x0, y0, 0, 0], dtype=np.float32)
            pts = pts + np.array([x0, y0], dtype=np.float32)
            found.append((box, score, pts))
    if not found:
        return []
    boxes = np.stack([f[0] for f in found])
    scores = np.array([f[1] for f in found], dtype=np.float32)
    out = []
    for i in nms(boxes, scores, 0.3):
        box, score, pts = found[i]
        if box[2] < 20 or box[3] < 20:  # too small to recognize anyone
            continue
        out.append((box, score, q8(embed_face(img, pts))))
    return out


def frac(box, w, h):
    x, y, bw, bh = (float(v) for v in box)
    x0, y0 = min(1.0, max(0.0, x / w)), min(1.0, max(0.0, y / h))
    return x0, y0, min(1.0 - x0, max(0.0, bw / w)), min(1.0 - y0, max(0.0, bh / h))


def main():
    data = sys.stdin.buffer.read(32 << 20)
    img = Image.open(io.BytesIO(data))
    img.draft("RGB", (SIZE * 2, SIZE * 2))  # large JPEGs are decoded smaller
    img = img.convert("RGB")
    w, h = img.size
    found = objects(img)
    for label, score, box in found:
        print("%s %.3f %.4f %.4f %.4f %.4f" % ((label, score) + frac(box, w, h)))
    people = [o for o in found if o[0] == "person"]
    if FACES and people:
        for box, score, emb in faces_of(img, people):
            print("face %.3f %.4f %.4f %.4f %.4f %s" % ((score,) + frac(box, w, h) + (emb,)))


if __name__ == "__main__":
    main()
