#!/bin/sh
# Enrolls this server with the CA, then starts sshd.
set -eu

CA="${SSH_CA_URL:-http://ssh-ca:8080}"
KEY=/etc/ssh/ssh_host_ed25519_key

echo "Waiting for the CA at $CA ..."
until curl -fsS "$CA/health" >/dev/null 2>&1; do sleep 1; done

# 1. Trust user certificates signed by the user CA.
curl -fsS "$CA/ca/user.pub" -o /etc/ssh/ca_user_signing_key.pub
echo "Trusting user CA: $(ssh-keygen -lf /etc/ssh/ca_user_signing_key.pub)"

# 2. Create a host key and get it signed by the host CA.
[ -f "$KEY" ] || ssh-keygen -q -t ed25519 -N '' -f "$KEY"
curl -fsS -H "Authorization: Bearer $HOST_ENROLL_TOKEN" \
     -d "{\"public_key\": \"$(cat "$KEY.pub")\", \"hostnames\": [\"cert-server\", \"localhost\"]}" \
     "$CA/sign/host" -o "$KEY-cert.pub"
echo "Got host certificate:"
ssh-keygen -Lf "$KEY-cert.pub" | sed -n '2,11p'

# 3. Get the revocation list, and keep it fresh in the background.
#    sshd re-reads RevokedKeys on every login, so no restart is needed.
curl -fsS "$CA/krl" -o /etc/ssh/revoked.krl
(
  while sleep "${KRL_REFRESH_SECONDS:-5}"; do
    curl -fsS "$CA/krl" -o /etc/ssh/revoked.krl.tmp \
      && mv /etc/ssh/revoked.krl.tmp /etc/ssh/revoked.krl
  done
) &

exec /usr/sbin/sshd -D -e
