# Two-factor authentication (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Two-factor authentication"
SEC=$(u POST /api/me/2fa/setup -d "{\"password\":\"$USER_PASS\"}" | py 'print(d["secret"])')
check "2FA enabled" "$(u POST /api/me/2fa/enable -d "{\"code\":\"$(python3 -I vm/totp.py $SEC)\"}" | py 'print(len(d["recoveryCodes"]))')" "8"
check "password alone refused" "$(curl -s -X POST -H 'X-Strata: 1' $B/api/login -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}")" '"twoFactor":true'
sleep 31
check "login with code" "$(curl -s -X POST -H 'X-Strata: 1' $B/api/login -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\",\"code\":\"$(python3 -I vm/totp.py $SEC)\"}")" '"role":"user"'
check "admin reset" "$(c POST /api/users/$USER_NAME/2fa/reset)" '"ok":true'
u POST /api/login -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}" >/dev/null
