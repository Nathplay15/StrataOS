#!/bin/bash
# Resource measurement of a StrataOS test VM (run INSIDE the VM as root).
#   ./vm/vm.sh ssh 'sudo tee /root/pm.sh >/dev/null' < vm/perf-measure.sh
#   ./vm/vm.sh ssh 'sudo bash /root/pm.sh idle 1200'
#   ./vm/vm.sh ssh "sudo bash /root/pm.sh job fulltext POST /api/files/fulltext/reindex"
# Prints a summary for the strata.service cgroup and the whole system over the
# window: CPU (mean and 5 s peak), RSS/PSS, threads, voluntary context
# switches (~wakeups), timers, disk I/O per hour, files written (fatrace),
# commands executed (forkstat), and any access to the data disks.
# Needs: fatrace forkstat linux-perf. Measurement only, changes nothing.
set -u
if [ "${1:-}" = job ]; then
  # pm.sh job <label> <METHOD> <api path> [json body]: runs one background job
  # through the API and reports its duration, CPU, memory, I/O and priorities.
  shift; NAME=$1 M=$2 P=$3 BODY=${4:-{\}}
  CG=/sys/fs/cgroup/system.slice/strata.service J=$(mktemp)
  c() { curl -s -b $J -c $J -H 'X-Strata: 1' -H 'Content-Type: application/json' "$@"; }
  c -X POST localhost:7070/api/login -d '{"username":"admin","password":"Strata-Test-2026"}' >/dev/null
  cpu0=$(awk '/^usage_usec/{print $2}' $CG/cpu.stat); io0=$(awk '{for(i=2;i<=NF;i++){split($i,a,"=");if(a[1]=="rbytes")r+=a[2];if(a[1]=="wbytes")w+=a[2]}}END{print r+0,w+0}' $CG/io.stat)
  t0=$(date +%s.%N); id=$(c -X "$M" "localhost:7070$P" -d "$BODY" | python3 -c 'import sys,json; print(json.load(sys.stdin).get("id",""))' 2>/dev/null)
  mem=0; prio=""; n=0
  while :; do
    m=$(cat $CG/memory.current); [ $m -gt $mem ] && mem=$m
    if [ $((n % 5)) = 2 ]; then
      pids=$(head -20 $CG/cgroup.procs | paste -sd,)
      prio=$(top -H -b -n2 -d1 -p "$pids" | awk '/^top -/{k++} k==2 && $1 ~ /^[0-9]+$/ && $9+0 > 5 {printf "%s:%s(ni %s, %s%%) ", $1, $12, $4, $9}')
      [ -n "$prio" ] && { pr=$prio; io=$(for t in $(echo "$prio" | grep -oE '(^| )[0-9]+:' | tr -d ': '); do ionice -p $t 2>/dev/null; done | sort | uniq -c | tr '\n' ' '); }
    fi
    n=$((n+1)); sleep 1
    st=$(c "localhost:7070/api/jobs/$id" | python3 -c 'import sys,json; print(json.load(sys.stdin).get("status",""))' 2>/dev/null)
    [ "$st" != running ] && break
    [ $n -gt 3600 ] && break
  done
  t1=$(date +%s.%N); cpu1=$(awk '/^usage_usec/{print $2}' $CG/cpu.stat); io1=$(awk '{for(i=2;i<=NF;i++){split($i,a,"=");if(a[1]=="rbytes")r+=a[2];if(a[1]=="wbytes")w+=a[2]}}END{print r+0,w+0}' $CG/io.stat)
  set -- $io0 $io1
  echo "$NAME: job $id -> $st in $(awk "BEGIN{printf \"%.1f\", $t1 - $t0}") s; CPU $(( (cpu1-cpu0)/1000 )) ms; cgroup mem peak $((mem/1048576)) MiB; read $((($3-$1)/1048576)) MiB, written $((($4-$2)/1048576)) MiB"
  echo "  busy threads seen: ${pr:-none}"; echo "  their io class: ${io:-n/a}"
  rm -f $J; exit 0
fi
LABEL=${1:-idle} DUR=${2:-600}
OUT=/dev/shm/pm-$LABEL; rm -rf "$OUT"; mkdir -p "$OUT"
CG=/sys/fs/cgroup/system.slice/strata.service
PID=$(systemctl show -p MainPID --value strata)
HZ=$(getconf CLK_TCK)
DATA=$(lsblk -dno NAME,SERIAL | awk '$2 ~ /^STRATA-/ {print $1}' | tr '\n' ' ')
SYSD=$(lsblk -dno NAME,SERIAL | awk '$2 !~ /^STRATA-/ && $1 !~ /^(loop|sr|zram|nbd)/ {print $1}' | tr '\n' ' ')

cgcpu() { awk '/^usage_usec/ {print $2}' "$1/cpu.stat"; }
syscpu() { awk '/^cpu / {b=$2+$3+$4+$7+$8+$9; print b, b+$5+$6}' /proc/stat; } # busy, total (ticks)
vcs() { cat /proc/"$PID"/task/*/status 2>/dev/null | awk '/^voluntary_ctxt/ {v+=$2} /^nonvoluntary_ctxt/ {n+=$2} END {print v+0, n+0}'; }
cgio() { awk '{for(i=2;i<=NF;i++){split($i,a,"="); if(a[1]=="rbytes")r+=a[2]; if(a[1]=="wbytes")w+=a[2]; if(a[1]=="wios")wi+=a[2]}} END {print r+0, w+0, wi+0}' "$CG/io.stat"; }
blk() { for d in $1; do awk -v d=$d '{print d, $1, $3, $5, $7}' /sys/block/$d/stat; done; } # dev rIOs rSect wIOs wSect
ctxt() { awk '/^ctxt/ {c=$2} /^intr/ {i=$2} END {print c, i}' /proc/stat; }

fatrace -t -o "$OUT/fatrace" >/dev/null 2>&1 & FA=$!
forkstat -e exec > "$OUT/forkstat" 2>&1 & FK=$!
perf stat -a -x, -e timer:hrtimer_expire_entry,timer:timer_expire_entry,sched:sched_wakeup -o "$OUT/perf-sys" sleep "$DUR" & PS=$!
perf stat -x, -e timer:hrtimer_start,sched:sched_switch,syscalls:sys_enter_epoll_pwait,syscalls:sys_enter_nanosleep,syscalls:sys_enter_futex -p "$PID" -o "$OUT/perf-strata" sleep "$DUR" 2>/dev/null & PP=$!
sleep 1

c0=$(cgcpu $CG); r0=$(cgcpu /sys/fs/cgroup); s0=$(syscpu); v0=$(vcs); io0=$(cgio); x0=$(ctxt)
blk "$DATA" > "$OUT/data0"; blk "$SYSD" > "$OUT/sys0"
t0=$(date +%s.%N); peak=0; peaksys=0; prev=$c0; prevs=$(syscpu); rssmax=0; n=0
end=$(( $(date +%s) + DUR ))
while [ "$(date +%s)" -lt "$end" ]; do
  sleep 5
  c=$(cgcpu $CG); p=$(( (c - prev) / 50000 )); [ $p -gt $peak ] && peak=$p; prev=$c   # % of one CPU over 5 s
  s=$(syscpu); set -- $prevs $s; ps=$(( ( ($3-$1) * 1000 / ($4-$2+1) ) )); [ $ps -gt $peaksys ] && peaksys=$ps; prevs=$s
  m=$(cat $CG/memory.current); [ "$m" -gt $rssmax ] && rssmax=$m
done
t1=$(date +%s.%N)
c1=$(cgcpu $CG); r1=$(cgcpu /sys/fs/cgroup); s1=$(syscpu); v1=$(vcs); io1=$(cgio); x1=$(ctxt)
blk "$DATA" > "$OUT/data1"; blk "$SYSD" > "$OUT/sys1"
wait $PS $PP 2>/dev/null
kill $FA $FK 2>/dev/null; sleep 1

python3 - "$OUT" "$t0" "$t1" "$c0" "$c1" "$r0" "$r1" "$s0" "$s1" "$v0" "$v1" "$io0" "$io1" "$x0" "$x1" "$peak" "$peaksys" "$rssmax" "$PID" "$(nproc)" <<'EOF'
import sys, os, re, collections
out, t0, t1 = sys.argv[1], float(sys.argv[2]), float(sys.argv[3])
a = sys.argv[4:]
dt = t1 - t0
c0, c1, r0, r1 = map(int, a[0:4])
s0, s1, v0, v1, io0, io1, x0, x1 = [list(map(int, x.split())) for x in a[4:12]]
peak, peaksys, rssmax, pid, ncpu = int(a[12]), int(a[13]), int(a[14]), a[15], int(a[16])
h = 3600 / dt
print(f"== window {dt/60:.1f} min")
print(f"strata cgroup CPU: mean {(c1-c0)/1e4/dt:.3f} % of one CPU, 5s peak {peak} %")
print(f"all cgroups CPU:   mean {(r1-r0)/1e4/dt:.3f} % of one CPU ({ncpu} vCPU); system busy 5s peak {peaksys/10:.1f} % of all CPUs")
print(f"system busy (/proc/stat): {(s1[0]-s0[0])*100/(s1[1]-s0[1]):.3f} % of all CPUs")
print(f"strata threads: voluntary ctx switches {(v1[0]-v0[0])/dt:.1f}/s, involuntary {(v1[1]-v0[1])/dt:.1f}/s")
print(f"system: ctxt {(x1[0]-x0[0])/dt:.0f}/s, interrupts {(x1[1]-x0[1])/dt:.0f}/s")
print(f"strata cgroup I/O: read {(io1[0]-io0[0])/1024*h:.0f} KiB/h, written {(io1[1]-io0[1])/1024*h:.0f} KiB/h ({(io1[2]-io0[2])*h:.0f} write IOs/h)")
def blk(n):
    d = {}
    for f in (n+"0", n+"1"):
        for l in open(os.path.join(out, f)):
            p = l.split(); d.setdefault(p[0], []).append(list(map(int, p[1:])))
    for dev, (b, e) in sorted(d.items()):
        print(f"  {dev}: reads {(e[0]-b[0])*h:.0f} IO/h ({(e[1]-b[1])*512/1024*h:.0f} KiB/h), writes {(e[2]-b[2])*h:.0f} IO/h ({(e[3]-b[3])*512/1024*h:.0f} KiB/h)")
print("system disk:"); blk("sys")
print("data disks:"); blk("data")
st = open(f"/proc/{pid}/status").read()
sm = open(f"/proc/{pid}/smaps_rollup").read()
g = lambda t, k: int(re.search(rf"^{k}:\s+(\d+)", t, re.M).group(1))
print(f"strata main: RSS {g(sm,'Rss')/1024:.1f} MiB, PSS {g(sm,'Pss')/1024:.1f} MiB (anon {g(sm,'Anonymous')/1024:.1f}), threads {g(st,'Threads')}")
cg = "/sys/fs/cgroup/system.slice/strata.service"
ms = dict(l.split() for l in open(cg + "/memory.stat"))
print(f"strata cgroup memory.current {int(open(cg+'/memory.current').read())/2**20:.1f} MiB (max seen {rssmax/2**20:.1f}), anon {int(ms['anon'])/2**20:.1f}, file {int(ms['file'])/2**20:.1f}")
procs = [p.strip() for p in open(cg + "/cgroup.procs")]
names = collections.Counter(open(f"/proc/{p}/comm").read().strip() for p in procs if os.path.exists(f"/proc/{p}"))
print(f"strata cgroup processes: {dict(names)}")
mi = dict((l.split(':')[0], int(l.split()[1])) for l in open('/proc/meminfo'))
print(f"system memory used {(mi['MemTotal']-mi['MemAvailable'])/1024:.0f} MiB of {mi['MemTotal']/1024:.0f} (cached {mi['Cached']/1024:.0f}, swap used {(mi['SwapTotal']-mi['SwapFree'])/1024:.0f})")
for f in ("perf-sys", "perf-strata"):
    try:
        for l in open(os.path.join(out, f)):
            p = l.strip().split(",")
            if len(p) > 2 and p[0].replace(".", "").isdigit():
                print(f"{f}: {p[2]} {int(float(p[0]))/dt:.1f}/s")
    except FileNotFoundError: pass
# fatrace: "HH:MM:SS.ffffff comm(pid): TYPES path"
wr, data_acc = collections.Counter(), collections.Counter()
mounts = [l.split()[1] for l in open("/proc/mounts") if l.split()[1].startswith(("/srv/strata/", "/mnt/", "/volume"))]
try:
    for l in open(os.path.join(out, "fatrace"), errors="replace"):
        m = re.match(r"\S+ (.+?)\((\d+)\): (\S+) (.*)", l.rstrip())
        if not m: continue
        comm, typ, path = m.group(1), m.group(3), m.group(4)
        if comm in ("fatrace", "forkstat", "perf", "python3"): continue
        if "W" in typ: wr[(comm, re.sub(r"\d{4,}", "N", path))] += 1
        if any(path.startswith(mp + "/") or path == mp for mp in mounts): data_acc[(comm, typ, path)] += 1
except FileNotFoundError: pass
print(f"files written ({sum(wr.values())} write events, per hour):")
for (comm, path), n in wr.most_common(15): print(f"  {n*h:7.0f}/h {comm}: {path}")
print(f"data volume accesses ({sum(data_acc.values())} events; mounts {mounts}):")
for (comm, typ, path), n in data_acc.most_common(10): print(f"  {n*h:7.0f}/h {comm} {typ}: {path}")
ex = collections.Counter()
for l in open(os.path.join(out, "forkstat"), errors="replace"):
    p = l.split()
    if len(p) >= 4 and p[1] == "exec": ex[" ".join(p[3:5])[:60]] += 1
print(f"commands executed ({sum(ex.values())}, {sum(ex.values())*h:.0f}/h):")
for c, n in ex.most_common(15): print(f"  {n*h:6.0f}/h {c}")
EOF
