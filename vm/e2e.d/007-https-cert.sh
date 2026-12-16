# HTTPS certificate (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "HTTPS certificate"
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj "/CN=nas.strata.test" -keyout "$TMP/c.key" -out "$TMP/c.pem" 2>/dev/null
python3 -c "import json,sys; print(json.dumps({'cert':open(sys.argv[1]).read(),'key':open(sys.argv[2]).read()}))" "$TMP/c.pem" "$TMP/c.key" > "$TMP/cert.json"
check "certificate imported" "$(c PUT /api/system/certificates/custom -d @"$TMP/cert.json")" '"ok":true'
check "served on HTTPS" "$(echo | openssl s_client -connect localhost:$HTTPS_PORT 2>/dev/null | openssl x509 -noout -subject)" "nas.strata.test"
c DELETE /api/system/certificates/custom >/dev/null
