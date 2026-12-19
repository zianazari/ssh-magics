# SSH Certificates lab

A working SSH Certificate Authority, written in Go, with a server that accepts **only** certificates from it. User certificates live for **10 minutes**: after that, no new session can start. Revocation works through a KRL.

To learn how SSH certificates work first, read the [SSH Certificates section](../README.md#ssh-certificates-short-lived-access) of the main README.

![SSH certificates](../docs/images/ssh-certificates.svg)

## What runs

| Service       | Role | From your machine |
|---------------|------|-------------------|
| `ssh-ca`      | The CA ([`cmd/ssh-ca`](cmd/ssh-ca)). Holds the user CA and host CA private keys, signs certificates, publishes the KRL | `http://localhost:9000` |
| `cert-server` | Target SSH server. Trusts the user CA; no passwords, no `authorized_keys` | `ssh -p 2223 ...@localhost` |
| `client`      | "Your machine": `ssh` plus the [`ssh-cert`](cmd/ssh-cert) CLI | `docker compose exec client sh` |

Lab accounts (set in [`ca/users.json`](ca/users.json) and [`server/Dockerfile`](server/Dockerfile)):

| CA user | CA password  | Principals in the certificate | Can log in to the server as |
|---------|--------------|-------------------------------|-----------------------------|
| `alice` | `alice-pass` | `alice`, `ops`                | `alice`, `deploy`           |
| `bob`   | `bob-pass`   | `bob`                         | `bob`                       |

The server account `deploy` accepts anyone whose certificate has the principal `ops` (see `/etc/ssh/principals/deploy`).

Admin token for `list` and `revoke`: `admin-secret`. All secrets here are for the lab only.

## Start

```bash
cd certificates
docker compose up -d --build
docker compose logs cert-server   # shows the server getting its host certificate
```

When `cert-server` starts, it enrolls itself with the CA ([`server/entrypoint.sh`](server/entrypoint.sh)):

1. It downloads the **user CA public key** and trusts it (`TrustedUserCAKeys`).
2. It creates a host key and gets a **host certificate** for it (`HostCertificate`).
3. It downloads the **KRL** and refreshes it every 5 seconds (`RevokedKeys`).

## Walkthrough

Open a shell on "your machine":

```bash
docker compose exec client sh
```

The commands below run inside that shell.

### 1. Without a certificate you get nothing

```bash
ssh alice@cert-server
# The authenticity of host 'cert-server' can't be established ...   -> answer "no"
```

There are two problems. The client doesn't know the server yet, and the server has no password login and no `authorized_keys`, so there is nothing to log in with.

### 2. Trust the host CA (host certificates)

```bash
ssh-cert trust
cat ~/.ssh/known_hosts
# @cert-authority * ssh-ed25519 AAAA...
```

That single line trusts **every** server with a host certificate from this CA, so the "authenticity of host" prompt never appears again. A server with a fake identity is rejected, because its host key has no valid certificate.

### 3. Get a certificate (valid 10 minutes)

```bash
ssh-cert login -u alice
# CA password for alice:   <- type: alice-pass
# Created a new key pair: /root/.ssh/id_ed25519 (the private key never leaves this machine)
# Certificate saved to /root/.ssh/id_ed25519-cert.pub
#   serial:      2
#   key id:      alice@ssh-ca#2
#   principals:  alice, ops
#   valid until: 13:39:29 (10m0s from now)
```

Only the **public** key went to the CA. Look inside the certificate:

```bash
ssh-keygen -Lf ~/.ssh/id_ed25519-cert.pub
```

```
Type: ssh-ed25519-cert-v01@openssh.com user certificate
Signing CA: ED25519 SHA256:2vJ/38Y7... (using ssh-ed25519)
Key ID: "alice@ssh-ca#2"
Serial: 2
Valid: from 2026-12-19T13:29:29 to 2026-12-19T13:39:29
Principals:
        alice
        ops
Critical Options: (none)
Extensions:
        permit-port-forwarding
        permit-pty
```

The CA, not the user, sets the lifetime. Asking for longer is refused:

```bash
ssh-cert login -u alice -ttl 20m
# ssh-cert: CA refused: ttl 20m0s is longer than the allowed maximum 10m0s
```

### 4. Log in

`ssh` finds `id_ed25519-cert.pub` next to `id_ed25519` and uses it automatically:

```bash
ssh alice@cert-server whoami    # alice
ssh deploy@cert-server whoami   # deploy  (allowed by principal "ops")
ssh bob@cert-server             # Permission denied: no principal "bob"
```

On the server, every login is logged with the certificate's Key ID and serial:

```bash
docker compose logs cert-server | grep Accepted
# Accepted publickey for deploy ... ED25519-CERT ... ID alice@ssh-ca#2 (serial 2) CA ED25519 ...
```

### 5. Wait for it to expire

To skip the 10-minute wait, ask for a 1-minute certificate:

```bash
ssh-cert login -u alice -ttl 1m
ssh alice@cert-server            # works
sleep 65
ssh alice@cert-server            # Permission denied
```

The server log shows `Certificate invalid: expired`. A session you opened *before* the expiry keeps running: the certificate is checked only when a session starts.

### 6. Revoke a certificate before it expires

As the admin (from your machine, or from the client container):

```bash
export SSH_CA_ADMIN_TOKEN=admin-secret
ssh-cert list
# SERIAL  KEY ID           PRINCIPALS  VALID UNTIL  STATUS
# 2       alice@ssh-ca#2   alice,ops   13:39:29     valid
ssh-cert revoke -serial 2
```

Within about 5 seconds the server downloads the new KRL, and the certificate is refused even though it hasn't expired (`revoked by file /etc/ssh/revoked.krl` in the server log). You can also check a certificate against the KRL yourself:

```bash
wget -qO /tmp/krl $SSH_CA_URL/krl
ssh-keygen -Qf /tmp/krl ~/.ssh/id_ed25519-cert.pub
# /root/.ssh/id_ed25519-cert.pub (/root/.ssh/id_ed25519-cert.pub): REVOKED
```

### 7. A certificate from another CA is useless

Anyone can run `ssh-keygen -s`, but the server trusts only its own CA:

```bash
ssh-keygen -t ed25519 -N '' -f fake_ca
ssh-keygen -t ed25519 -N '' -f mallory
ssh-keygen -s fake_ca -I mallory -n alice -V +10m mallory.pub
ssh -i mallory alice@cert-server     # Permission denied
```

## From your own machine (optional)

If you have Go installed, you can use the CLI on your machine against the published ports. Use a separate key file so your own `~/.ssh/id_ed25519` is not touched:

```bash
export SSH_CA_URL=http://localhost:9000
go run ./cmd/ssh-cert trust
go run ./cmd/ssh-cert login -u alice -key ./alice_key
ssh -p 2223 -i ./alice_key alice@localhost
```

The host certificate lists both `cert-server` and `localhost`, so host verification works here too.

## Automated tests

[`test.sh`](test.sh) runs every scenario above and checks the result (about 75 seconds, because it waits for a 1-minute certificate to expire):

```bash
./test.sh
# ...
# 21 passed, 0 failed
```

## CA API

| Method & path | Auth | Purpose |
|---------------|------|---------|
| `GET /ca/user.pub` | none | User CA public key, for `TrustedUserCAKeys` |
| `GET /ca/host.pub` | none | Host CA public key, for `@cert-authority` in `known_hosts` |
| `POST /sign/user` | username + password | `{"username", "password", "public_key", "ttl"?}` returns the certificate |
| `POST /sign/host` | `Bearer` host enrollment token | `{"public_key", "hostnames"}` returns a host certificate |
| `GET /krl` | none | Current KRL (binary), for `RevokedKeys` |
| `GET /certs` | `Bearer` admin token | Issued user certificates |
| `POST /revoke` | `Bearer` admin token | `{"serial": N}` |

Certificates are signed with [`golang.org/x/crypto/ssh`](https://pkg.go.dev/golang.org/x/crypto/ssh), and the KRL is encoded in Go following OpenSSH's [PROTOCOL.krl](https://github.com/openssh/openssh-portable/blob/master/PROTOCOL.krl) ([`krl.go`](cmd/ssh-ca/krl.go)).

## Lab shortcuts you should not copy to production

| In this lab | In production |
|-------------|---------------|
| Plain HTTP | HTTPS only |
| Passwords in `users.json` | SSO / OIDC with MFA before signing |
| CA private keys in a Docker volume | An HSM or cloud KMS, or a dedicated hardened machine |
| Static admin and enrollment tokens | Per-host identity (cloud instance identity, mTLS) |
| `ValidAfter` = now | Back-date by a minute or two to allow for clock drift between machines |
| `PerSourcePenalties no` in `sshd_config` | Keep the default (on); the lab turns it off only because the tests fail on purpose |
| KRL polled every 5 seconds | Push or poll less often, and alert if a server's KRL gets old |

Ready-made tools that do all this: HashiCorp Vault (SSH secrets engine), Smallstep `step-ca`, Teleport.

## Clean up

```bash
docker compose down -v   # -v also deletes the CA keys in the ca-data volume
```
