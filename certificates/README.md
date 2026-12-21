# SSH Certificates lab

Get a **10-minute certificate** from a CA, and use it to log in to a server that has no passwords and no `authorized_keys`.

New to SSH certificates? Read the [SSH Certificates section](../README.md#ssh-certificates-short-lived-access) of the main README first.

![SSH certificates](../docs/images/ssh-certificates.svg)

## What runs

- **`ssh-ca`**: the Certificate Authority. It signs certificates.
- **`cert-server`**: an SSH server that accepts only certificates signed by `ssh-ca`.
- **`client`**: plays your machine. It has `ssh` and the `ssh-cert` tool.

Users: **`alice`** (password `alice-pass`) and **`bob`** (password `bob-pass`).

## Quick start

```bash
cd certificates
docker compose up -d --build
docker compose exec client sh
```

Inside the client:

```bash
ssh-cert trust             # 1. trust servers signed by the CA
ssh-cert login -u alice    # 2. get a certificate (password: alice-pass)
ssh alice@cert-server      # 3. log in, with no password
```

That's it. After 10 minutes, step 3 stops working. Run step 2 again to get a new certificate.

## What just happened

1. `ssh-cert trust` added the CA to `~/.ssh/known_hosts`, so you trust the server without the "authenticity of host" prompt.
2. `ssh-cert login` created a key pair, sent only the **public** key to the CA, and saved the signed certificate as `~/.ssh/id_ed25519-cert.pub`.
3. `ssh` used that certificate automatically. The server checked that the CA signed it, that it allows the account `alice`, and that it hasn't expired.

To see what's inside the certificate, run `ssh-keygen -Lf ~/.ssh/id_ed25519-cert.pub`.

## What is `ssh-cert`?

`ssh-cert` is a small tool written for this lab, in Go ([code](cmd/ssh-cert/main.go)). It is **not** part of OpenSSH. It only saves typing: it creates your key, talks to the CA over HTTP, and saves the files where `ssh` looks for them.

| Command | What it does |
|---------|--------------|
| `ssh-cert trust` | Adds the CA's host key to `~/.ssh/known_hosts` |
| `ssh-cert login -u alice` | Creates a key pair if needed, sends the public key to the CA, saves the certificate |
| `ssh-cert list` | Lists issued certificates (admin) |
| `ssh-cert revoke -serial 2` | Revokes a certificate (admin) |

### The same without `ssh-cert`

Run these on your own machine, from the `certificates` folder (they need `curl` and `jq`). The CA is at `localhost:9000` and the server at `localhost:2223`. A separate key file (`./alice_key`) keeps your own `~/.ssh/id_ed25519` untouched.

```bash
# ssh-cert trust
echo "@cert-authority * $(curl -s localhost:9000/ca/host.pub)" >> ~/.ssh/known_hosts

# ssh-cert login -u alice
ssh-keygen -t ed25519 -N '' -f ./alice_key
curl -s localhost:9000/sign/user \
  -d "{\"username\":\"alice\",\"password\":\"alice-pass\",\"public_key\":\"$(cat ./alice_key.pub)\"}" \
  | jq -j .certificate > ./alice_key-cert.pub

ssh -p 2223 -i ./alice_key alice@localhost

# ssh-cert list
curl -s -H "Authorization: Bearer admin-secret" localhost:9000/certs

# ssh-cert revoke -serial 2
curl -s -H "Authorization: Bearer admin-secret" localhost:9000/revoke -d '{"serial": 2}'
```

What the CA does when it signs is the standard OpenSSH command. The difference is that the CA keeps its private key to itself and checks your password first:

```bash
ssh-keygen -s ca_user_signing_key -I alice -n alice,ops -V +10m id_ed25519.pub
```

In real setups, a ready-made tool plays the role of `ssh-cert`: `step ssh login` (Smallstep), `vault write ssh-client-signer/sign/...` (HashiCorp Vault) or `tsh login` (Teleport).

## More to try

All of these run inside the client.

**Watch it expire.** Ask for a 1-minute certificate:

```bash
ssh-cert login -u alice -ttl 1m
sleep 65
ssh alice@cert-server       # Permission denied
```

A session you opened before the expiry keeps running: the certificate is checked only when a session starts.

**Log in as another account.** Alice's certificate also has the name `ops`, which the server accepts for the account `deploy`. Bob's certificate doesn't:

```bash
ssh deploy@cert-server      # works with alice's certificate
```

**Revoke a certificate before it expires:**

```bash
export SSH_CA_ADMIN_TOKEN=admin-secret
ssh-cert list               # find the serial number
ssh-cert revoke -serial 2
ssh alice@cert-server       # Permission denied (after about 5 seconds)
```

**Try a fake CA.** Anyone can sign a certificate, but the server trusts only its own CA:

```bash
ssh-keygen -t ed25519 -N '' -f fake_ca
ssh-keygen -t ed25519 -N '' -f mallory
ssh-keygen -s fake_ca -I mallory -n alice -V +10m mallory.pub
ssh -i mallory alice@cert-server     # Permission denied
```

## Change the 10-minute limit

Edit [`.env`](.env) and restart the CA:

```bash
USER_CERT_MAX_TTL=30m
```
```bash
docker compose up -d
```

You can also give one user their own limit with `max_ttl` in [`ca/users.json`](ca/users.json). Bob already has `"max_ttl": "5m"`. Restart with `docker compose restart ssh-ca` after editing it.

## Run the tests

```bash
./test.sh       # about 75 seconds; ends with "22 passed, 0 failed"
```

## Clean up

```bash
docker compose down -v      # -v also deletes the CA's keys
```

---

<details>
<summary><b>Reference: how the server is set up</b></summary>

When `cert-server` starts, [`server/entrypoint.sh`](server/entrypoint.sh):

1. downloads the CA's public key for users and trusts it (`TrustedUserCAKeys`),
2. creates a host key and gets a host certificate for it (`HostCertificate`),
3. downloads the revocation list and refreshes it every 5 seconds (`RevokedKeys`).

Which certificate names (principals) may log in to which account is set in [`server/Dockerfile`](server/Dockerfile):

| Account  | Accepts principal | Who has it |
|----------|-------------------|------------|
| `alice`  | `alice`           | alice      |
| `bob`    | `bob`             | bob        |
| `deploy` | `ops`             | alice      |

Every login is logged with the certificate's ID and serial: `docker compose logs cert-server | grep Accepted`.

</details>

<details>
<summary><b>Reference: settings</b></summary>

| Setting | Where | Default |
|---------|-------|---------|
| `USER_CERT_MAX_TTL`: longest user certificate | [`.env`](.env) | `10m` |
| `max_ttl`: limit for one user (shorter or longer) | [`ca/users.json`](ca/users.json) | the global limit |
| `HOST_CERT_TTL`: host certificate lifetime | [`.env`](.env) | `720h` (30 days) |

Durations look like `90s`, `10m`, `1h30m`. A request above the limit is refused, not shortened. New limits apply to new certificates only. The CA refuses to start if a value is invalid.

</details>

<details>
<summary><b>Reference: use it from your own machine</b></summary>

With Go installed, use the published ports. Use a separate key file so your own `~/.ssh/id_ed25519` is not touched:

```bash
export SSH_CA_URL=http://localhost:9000
go run ./cmd/ssh-cert trust
go run ./cmd/ssh-cert login -u alice -key ./alice_key
ssh -p 2223 -i ./alice_key alice@localhost
```

</details>

<details>
<summary><b>Reference: CA API</b></summary>

| Method & path | Auth | Purpose |
|---------------|------|---------|
| `GET /ca/user.pub` | none | CA public key for user certificates (`TrustedUserCAKeys`) |
| `GET /ca/host.pub` | none | CA public key for host certificates (`@cert-authority`) |
| `POST /sign/user` | username + password | `{"username", "password", "public_key", "ttl"?}` returns a certificate |
| `POST /sign/host` | host enrollment token | `{"public_key", "hostnames"}` returns a host certificate |
| `GET /krl` | none | Revocation list (`RevokedKeys`) |
| `GET /certs` | admin token | List issued certificates |
| `POST /revoke` | admin token | `{"serial": N}` |

Code: [`cmd/ssh-ca`](cmd/ssh-ca) (the CA) and [`cmd/ssh-cert`](cmd/ssh-cert) (the client).

</details>

<details>
<summary><b>Reference: lab shortcuts you should not copy to production</b></summary>

| In this lab | In production |
|-------------|---------------|
| Plain HTTP | HTTPS only |
| Passwords in `users.json` | SSO with MFA before signing |
| CA private keys in a Docker volume | An HSM, cloud KMS, or a dedicated hardened machine |
| Fixed admin and enrollment tokens | A real identity for each host |
| Certificates start exactly "now" | Start a minute or two early, in case clocks differ |
| `PerSourcePenalties no` on the server | Keep it on; the lab turns it off because the tests fail on purpose |

Ready-made tools that do this: HashiCorp Vault, Smallstep `step-ca`, Teleport.

</details>
