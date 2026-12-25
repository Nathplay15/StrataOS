# shellcheck shell=bash
# 0.23 new layout, sign-in and setup (B11): the background of the sign-in
# page chosen by an administrator (PUT/DELETE /api/login/background), read
# by anyone before signing in, announced by GET /api/setup.
section "0.23 sign-in page background"
IMG=$(mktemp --suffix=.png)
python3 -c "import zlib,struct,sys
def ch(t,d): return struct.pack('>I',len(d))+t+d+struct.pack('>I',zlib.crc32(t+d)&0xffffffff)
w,h=64,32; raw=b''.join(b'\x00'+b'\x30\x60\xc0'*w for _ in range(h))
sys.stdout.buffer.write(b'\x89PNG\r\n\x1a\n'+ch(b'IHDR',struct.pack('>IIBBBBB',w,h,8,2,0,0,0))+ch(b'IDAT',zlib.compress(raw))+ch(b'IEND',b''))" > "$IMG"
c DELETE /api/login/background >/dev/null
check "no background announced by default" "$(c GET /api/setup | py 'print("loginBackground" in d)')" "False"
check "anonymous read without one: 404" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/login/background")" "404"
check "a user cannot change it" "$(curl -s -o /dev/null -w '%{http_code}' -b "$J2" -X PUT -H 'X-Strata: 1' --data-binary @"$IMG" "$B/api/login/background")" "403"
check "an SVG is refused" "$(curl -s -b "$J" -X PUT -H 'X-Strata: 1' --data-binary '<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>' "$B/api/login/background")" "error"
check "an administrator sets it" "$(curl -s -b "$J" -X PUT -H 'X-Strata: 1' --data-binary @"$IMG" "$B/api/login/background" | py 'print(d["version"] > 0)')" "True"
check "announced by /api/setup" "$(curl -s "$B/api/setup" | py 'print(d.get("loginBackground", 0) > 0)')" "True"
check "read without signing in, as a JPEG" "$(curl -s -o /dev/null -w '%{http_code} %{content_type}' "$B/api/login/background")" "200 image/jpeg"
check "back to the default" "$(c DELETE /api/login/background; curl -s -o /dev/null -w '%{http_code}' "$B/api/login/background")" "404"
rm -f "$IMG"
