#!/usr/bin/env python3
"""A local fake S3 service for the cloud tiering e2e section (run on the
host; the NAS reaches it at http://10.0.2.2:<port>).

    python3 -I vm/test-s3.py <dir> [--port 8730] [--bucket tier]

Objects are files of <dir>/<bucket>/ (the key, with "/" kept as folders).
Single PUT, multipart uploads, GET, HEAD, DELETE and ListObjectsV2; every
request must carry an AWS Signature Version 4 header (not verified), and a
body with Content-MD5 must match it, as a real service checks. Prints
"ready" once listening.
"""
import base64
import hashlib
import http.server
import os
import sys
import urllib.parse
import xml.sax.saxutils as su

root = sys.argv[1]
port = int(sys.argv[sys.argv.index("--port") + 1]) if "--port" in sys.argv else 8730
bucket = sys.argv[sys.argv.index("--bucket") + 1] if "--bucket" in sys.argv else "tier"
os.makedirs(os.path.join(root, bucket), exist_ok=True)
uploads = {}


def safe(key):
    p = os.path.normpath(os.path.join(root, bucket, key))
    if not p.startswith(os.path.join(root, bucket) + os.sep):
        raise ValueError("bad key")
    return p


class H(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *a):
        pass

    def reply(self, code, body=b"", headers=None):
        self.send_response(code)
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def err(self, code, name):
        self.reply(code, f"<Error><Code>{name}</Code><Message>{name}</Message></Error>".encode())

    def parse(self):
        u = urllib.parse.urlsplit(self.path)
        q = urllib.parse.parse_qs(u.query, keep_blank_values=True)
        parts = urllib.parse.unquote(u.path).lstrip("/").split("/", 1)
        return parts[0], (parts[1] if len(parts) > 1 else ""), q

    def body(self):
        n = int(self.headers.get("Content-Length") or 0)
        data = self.rfile.read(n) if n else b""
        md5 = self.headers.get("Content-MD5")
        if md5 and base64.b64encode(hashlib.md5(data).digest()).decode() != md5:
            return None
        return data

    def handle_one(self):
        if not self.headers.get("Authorization", "").startswith("AWS4-HMAC-SHA256 "):
            return self.err(403, "AccessDenied")
        b, key, q = self.parse()
        data = self.body() if self.command in ("PUT", "POST") else b""
        if data is None:
            return self.err(400, "BadDigest")
        if b != bucket:
            return self.err(404, "NoSuchBucket")
        m = self.command
        if m == "GET" and not key and q.get("list-type") == ["2"]:
            prefix = q.get("prefix", [""])[0]
            out = []
            base = os.path.join(root, bucket)
            for d, _, files in os.walk(base):
                for f in files:
                    k = os.path.relpath(os.path.join(d, f), base)
                    if k.startswith(prefix):
                        out.append(f"<Contents><Key>{su.escape(k)}</Key></Contents>")
            return self.reply(200, ("<ListBucketResult>" + "".join(out) + "</ListBucketResult>").encode())
        if m == "POST" and "uploads" in q:
            uid = f"up{len(uploads) + 1}"
            uploads[uid] = {}
            return self.reply(200, f"<InitiateMultipartUploadResult><UploadId>{uid}</UploadId></InitiateMultipartUploadResult>".encode())
        if m == "PUT" and "uploadId" in q:
            up = uploads.get(q["uploadId"][0])
            if up is None:
                return self.err(404, "NoSuchUpload")
            up[int(q["partNumber"][0])] = data
            return self.reply(200, b"", {"ETag": '"p"'})
        if m == "POST" and "uploadId" in q:
            up = uploads.pop(q["uploadId"][0], None)
            if up is None:
                return self.err(404, "NoSuchUpload")
            p = safe(key)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            with open(p, "wb") as f:
                for n in sorted(up):
                    f.write(up[n])
            return self.reply(200, b"<CompleteMultipartUploadResult/>")
        if m == "DELETE" and "uploadId" in q:
            uploads.pop(q["uploadId"][0], None)
            return self.reply(204)
        p = safe(key)
        if m == "PUT":
            os.makedirs(os.path.dirname(p), exist_ok=True)
            with open(p, "wb") as f:
                f.write(data)
            return self.reply(200)
        if m in ("GET", "HEAD"):
            if not os.path.isfile(p):
                return self.reply(404) if m == "HEAD" else self.err(404, "NoSuchKey")
            with open(p, "rb") as f:
                body = f.read()
            if m == "HEAD":
                self.send_response(200)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                return
            return self.reply(200, body)
        if m == "DELETE":
            if os.path.isfile(p):
                os.remove(p)
            return self.reply(204)
        return self.err(400, "NotImplemented")

    do_GET = do_PUT = do_POST = do_DELETE = do_HEAD = handle_one


srv = http.server.ThreadingHTTPServer(("0.0.0.0", port), H)
print("ready", flush=True)
srv.serve_forever()
