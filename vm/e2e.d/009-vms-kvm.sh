# Virtual machines (nested KVM) (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Virtual machines (nested KVM)"
check "virtualisation installed" "$(job "$(c POST /api/system/components/vms/install)")" "success"
check "KVM available" "$(c GET /api/vms | py 'print(d["installed"], d["kvm"])')" "True True"
check "VM name validated" "$(c POST /api/vms -d '{"name":"../x","storage":"/srv/strata/main/Photos"}')" "invalid"
check "VM storage confined" "$(job "$(c POST /api/vms -d '{"name":"evil","os":"other","vcpus":1,"memoryMb":256,"diskGb":1,"storage":"/etc","network":"nat","firmware":"bios"}')")" "inside a volume"
check "VM created" "$(job "$(c POST /api/vms -d '{"name":"e2e-vm","os":"other","vcpus":1,"memoryMb":512,"diskGb":2,"storage":"/srv/strata/main/Photos","network":"nat","firmware":"uefi"}')")" "success"
check "VM running" "$(c GET /api/vms | py 'print([v["state"] for v in d["vms"] if v["name"]=="e2e-vm"])')" "running"
check "VM disk in the share" "$(vm "sudo ls /srv/strata/main/Photos/e2e-vm")" "disk0.qcow2"
check "VNC console over websocket" "$(python3 - "$J" "$B" <<'PY'
import socket, sys, base64, os
jar = [l.split("\t") for l in open(sys.argv[1]) if "\t" in l and not l.startswith("# ")]
cookie = "; ".join(f"{f[5]}={f[6].strip()}" for f in jar)
port = int(sys.argv[2].rsplit(":", 1)[1])
s = socket.create_connection(("localhost", port), timeout=10)
key = base64.b64encode(os.urandom(16)).decode()
s.sendall(f"GET /api/vms/e2e-vm/vnc HTTP/1.1\r\nHost: localhost:{port}\r\nOrigin: http://localhost:{port}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Protocol: binary\r\nCookie: {cookie}\r\n\r\n".encode())
data = b""
while b"RFB" not in data and len(data) < 4096:
    chunk = s.recv(4096)
    if not chunk:
        break
    data += chunk
print("RFB" if b"RFB 003" in data else data[:200])
PY
)" "RFB"
check "VM forced off" "$(c POST /api/vms/e2e-vm/destroy)" '"ok":true'
check "VM resources changed offline" "$(c POST /api/vms/e2e-vm/resources -d '{"vcpus":2,"memoryMb":768}')" '"ok":true'
check "new resources" "$(c GET /api/vms | py 'print([(v["vcpus"], v["memoryMb"]) for v in d["vms"] if v["name"]=="e2e-vm"])')" "(2, 768)"
check "VM deleted" "$(c DELETE '/api/vms/e2e-vm?disks=1')" '"ok":true'
check "VM files removed" "$(vm "sudo ls /srv/strata/main/Photos/e2e-vm 2>&1")" "No such file"
