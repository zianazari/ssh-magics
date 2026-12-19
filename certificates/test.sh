#!/bin/sh
# End-to-end tests for the SSH certificates lab.
# Run from this folder after: docker compose up -d --build
# Takes about 75 seconds, because it waits for a 1-minute certificate to expire.
set -u

pass=0
fail=0

# Run a command inside the "client" container (your machine).
c() { docker compose exec -T client sh -c "$1"; }

# ssh into cert-server from the client with a given key; no prompts allowed.
SSH='ssh -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=5'

expect_ok() {
  if out=$(c "$2" 2>&1); then
    echo "  PASS  $1"; pass=$((pass + 1))
  else
    echo "  FAIL  $1"; echo "$out" | sed 's/^/        /'; fail=$((fail + 1))
  fi
}

expect_fail() {
  if out=$(c "$2" 2>&1); then
    echo "  FAIL  $1 (it should have been refused)"; echo "$out" | sed 's/^/        /'; fail=$((fail + 1))
  else
    echo "  PASS  $1"; pass=$((pass + 1))
  fi
}

# Start clean: a fresh key pair for alice and bob, nothing trusted yet.
c "rm -rf /root/.ssh /tmp/long-session && mkdir -p /root/.ssh \
   && ssh-keygen -q -t ed25519 -N '' -f /root/.ssh/alice && ssh-keygen -q -t ed25519 -N '' -f /root/.ssh/bob"

echo "== Host certificates"
expect_fail "unknown server is rejected before trusting the host CA" \
  "$SSH -i /root/.ssh/alice alice@cert-server true"
expect_ok   "ssh-cert trust adds the host CA to known_hosts" "ssh-cert trust"

echo "== Without a certificate"
expect_fail "plain key (no certificate) is refused" "$SSH -i /root/.ssh/alice alice@cert-server true"

echo "== Getting certificates from the CA"
expect_fail "wrong password is refused by the CA" \
  "SSH_CA_PASSWORD=wrong ssh-cert login -u alice -key /root/.ssh/alice"
expect_fail "TTL longer than the limit is refused by the CA" \
  "SSH_CA_PASSWORD=alice-pass ssh-cert login -u alice -ttl 1000h -key /root/.ssh/alice"
expect_ok   "alice gets a certificate (default: the global limit, USER_CERT_MAX_TTL)" \
  "SSH_CA_PASSWORD=alice-pass ssh-cert login -u alice -key /root/.ssh/alice"
expect_fail "bob cannot get more than his own limit (max_ttl 5m in users.json)" \
  "SSH_CA_PASSWORD=bob-pass ssh-cert login -u bob -ttl 6m -key /root/.ssh/bob"
expect_ok   "bob gets a certificate valid for exactly 5 minutes" \
  "SSH_CA_PASSWORD=bob-pass ssh-cert login -u bob -key /root/.ssh/bob \
   && ssh-keygen -Lf /root/.ssh/bob-cert.pub | awk '/Valid:/ {print \$3, \$5}' | { read a b; \
      [ \$(( \$(date -d \"\${b/T/ }\" +%s) - \$(date -d \"\${a/T/ }\" +%s) )) -eq 300 ]; }"

echo "== Principals"
expect_ok   "alice logs in as alice"                      "$SSH -i /root/.ssh/alice alice@cert-server whoami"
expect_ok   "alice logs in as deploy (principal 'ops')"   "$SSH -i /root/.ssh/alice deploy@cert-server whoami"
expect_fail "alice cannot log in as bob"                  "$SSH -i /root/.ssh/alice bob@cert-server true"
expect_ok   "bob logs in as bob"                          "$SSH -i /root/.ssh/bob bob@cert-server whoami"
expect_fail "bob cannot log in as deploy"                 "$SSH -i /root/.ssh/bob deploy@cert-server true"

echo "== A certificate from another CA"
expect_fail "self-signed certificate (fake CA) is refused" \
  "cd /root/.ssh && ssh-keygen -q -t ed25519 -N '' -f fake_ca && ssh-keygen -q -t ed25519 -N '' -f mallory \
   && ssh-keygen -q -s fake_ca -I mallory -n alice -V +10m mallory.pub && $SSH -i /root/.ssh/mallory alice@cert-server true"

echo "== Revocation"
serial=$(c "SSH_CA_PASSWORD=bob-pass ssh-cert login -u bob -key /root/.ssh/bob" | awk '/serial:/ {print $2}')
expect_ok   "bob's new certificate (serial $serial) works" "$SSH -i /root/.ssh/bob bob@cert-server true"
expect_ok   "admin revokes serial $serial" "SSH_CA_ADMIN_TOKEN=admin-secret ssh-cert revoke -serial $serial"
sleep 7 # the server refreshes the KRL every 5 seconds
expect_ok   "the KRL marks the certificate as revoked" \
  "wget -qO /tmp/krl \$SSH_CA_URL/krl && ssh-keygen -Qf /tmp/krl /root/.ssh/bob-cert.pub | grep -q REVOKED"
expect_fail "revoked certificate is refused, even though it has not expired" \
  "$SSH -i /root/.ssh/bob bob@cert-server true"

echo "== Expiry (1-minute certificate)"
expect_ok   "alice gets a 1-minute certificate" \
  "SSH_CA_PASSWORD=alice-pass ssh-cert login -u alice -ttl 1m -key /root/.ssh/alice"
expect_ok   "login works right away" "$SSH -i /root/.ssh/alice alice@cert-server true"
# Open a session now that stays open past the expiry time.
c "nohup $SSH -i /root/.ssh/alice alice@cert-server 'sleep 80; echo still-connected' > /tmp/long-session 2>&1 &"
echo "        waiting 65 seconds for the certificate to expire ..."
sleep 65
expect_fail "new login after expiry is refused" "$SSH -i /root/.ssh/alice alice@cert-server true"
sleep 20
expect_ok   "the session opened before expiry was not cut off" "grep -q still-connected /tmp/long-session"

echo
echo "$pass passed, $fail failed"
[ "$fail" -eq 0 ]
