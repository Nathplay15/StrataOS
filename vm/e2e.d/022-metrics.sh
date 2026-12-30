# Metrics (Prometheus, Grafana) (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Metrics (Prometheus, Grafana)"
check "metrics off by default" "$(curl -s -o /dev/null -w '%{http_code}' $B/metrics)" "404"
MT=$(c PUT /api/metrics -d '{"enabled":true}' | py 'print(d["token"])')
check "token required" "$(curl -s -o /dev/null -w '%{http_code}' -H 'Authorization: Bearer wrong' $B/metrics)" "401"
curl -s -H "Authorization: Bearer $MT" $B/metrics > "$TMP/metrics.txt"
check "metrics published" "$(grep -c '^strata_info\|^strata_cpu_seconds_total\|^strata_volume_size_bytes{volume="main"\|^strata_raid_healthy{array=' "$TMP/metrics.txt")" "11"
check "token masked in the settings" "$(c GET /api/settings | py 'print(d["metricsToken"])')" "********"
check "Grafana dashboard" "$(c GET /api/metrics/grafana | py 'print(d["title"], len(d["panels"]) > 5)')" "StrataOS True"
pull_image prom/prometheus:latest
check "Prometheus app installed" "$(job "$(c POST /api/apps/prometheus/install -d "{\"name\":\"prometheus\",\"values\":{\"DATA_DIR\":\"/srv/strata/main/apps/prometheus\",\"METRICS_TOKEN\":\"$MT\",\"WEB_PORT\":\"9090\",\"RETENTION\":\"7d\"}}")")" "success"
for _ in $(seq 1 60); do vm "curl -s 'http://localhost:9090/api/v1/query?query=strata_info'" | grep -q '"value"' && break; sleep 3; done
check "Prometheus scrapes the NAS" "$(vm "curl -s 'http://localhost:9090/api/v1/query?query=strata_info'")" '"version"'
