# SSH Magics

Cool things you can do with SSH, plus a small Docker lab to try each one yourself.

- [Run commands on a remote server](#run-commands-on-a-remote-server): run a command without logging in
- [Passwordless login with SSH keys](#passwordless-login-with-ssh-keys): log in with a key pair instead of a password
- [SSH Tunneling (Port Forwarding)](#ssh-tunneling-ssh-port-forwarding): local, remote and dynamic, with a [Docker lab](#hands-on-lab-docker-compose)
- [SSH Certificates](#ssh-certificates-short-lived-access): short-lived access through a CA, with a [Go lab](certificates/)

## Run commands on a remote server

You don't have to log in to a server to run something on it. Put the command after the address: `ssh` runs it on the server, prints the output on your machine, and disconnects.

```bash
ssh user@192.168.1.100 "uptime"
```

![Run commands on a remote server](docs/images/ssh-remote-command.svg)

### Several commands

Put them in one string:

```bash
ssh user@server "hostname; uptime; df -h /"      # ; runs every command
ssh user@server "cd /var/www && git pull"        # && stops at the first failure
```

For longer scripts, send them on standard input to a shell on the server:

```bash
ssh user@server 'sh -s' <<'EOF'
echo "Running on $(hostname)"
free -m
EOF

ssh user@server 'sh -s' < my-script.sh           # run a LOCAL script on the server
```

### Things to know

**Quotes decide where variables are expanded.** With double quotes, your own shell fills in `$HOME` before `ssh` runs. With single quotes, the server does:

```bash
ssh user@server "echo $HOME"    # YOUR home folder, e.g. /Users/you
ssh user@server 'echo $HOME'    # the server's home folder, e.g. /home/user
```

**Pipes can run on either side:**

```bash
ssh user@server "grep error /var/log/app.log"         # grep runs on the server
ssh user@server "cat /var/log/app.log" | grep error   # grep runs on your machine
```

**The exit code comes back,** so it works in scripts:

```bash
ssh user@server "systemctl is-active nginx" || echo "nginx is down"
```

**Interactive programs need `-t`** (a terminal): `ssh -t user@server top`

**Several servers:**

```bash
for host in web1 web2 web3; do ssh "$host" uptime; done
```

### Try it on the lab server

This repo includes a small SSH server that runs in Docker, so you can try everything here safely:

| Server | User | Password |
|--------|------|----------|
| `localhost:2222` | `user` | `password` |

The file [`ssh_config`](ssh_config) gives this server the short name `remote-server`, so `ssh -F ssh_config remote-server` means `ssh -p 2222 user@localhost`. Run these from the repo folder. Each command asks for the password (`password`):

```bash
docker compose up -d                                           # start the server

ssh -F ssh_config remote-server "uptime"                       # one command
ssh -F ssh_config remote-server "hostname; whoami; df -h /"    # several commands
ssh -F ssh_config remote-server 'echo $HOME'                   # /home/user (expanded on the server)
ssh -F ssh_config remote-server "echo $HOME"                   # your own home (expanded locally)
ssh -F ssh_config remote-server "exit 3"; echo "exit code: $?" # exit code: 3
```

The lab server runs Alpine Linux, which has `sh` but not `bash`, so use `sh -s` for scripts there.

## Passwordless login with SSH keys

Instead of typing a password, you prove who you are with a **key pair**. The **private key** stays on your machine, and the **public key** goes on the server. You set it up once, and after that `ssh` logs you in without asking for a password.

![Passwordless login with SSH keys](docs/images/ssh-keys.svg)

### Set it up

```bash
ssh-keygen -t ed25519      # 1. create a key pair (once)
ssh-copy-id user@server    # 2. copy the public key to the server (asks for the password one last time)
ssh user@server            # 3. log in, with no password
```

Step 1 creates two files:

| File | What it is | Share it? |
|------|------------|-----------|
| `~/.ssh/id_ed25519` | Private key | **Never**. It stays on your machine |
| `~/.ssh/id_ed25519.pub` | Public key | Yes. It goes on every server you want to log in to |

Step 2 adds your public key to `~/.ssh/authorized_keys` on the server. Without `ssh-copy-id`, you can do the same by hand:

```bash
cat ~/.ssh/id_ed25519.pub | ssh user@server \
  'mkdir -p ~/.ssh && chmod 700 ~/.ssh && cat >> ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys'
```

At login, the server sends a random challenge. Your `ssh` signs it with the private key, and the server checks the signature with the public key in `authorized_keys`. The private key itself never leaves your machine.

### Passphrase and ssh-agent

`ssh-keygen` asks for a **passphrase**. It encrypts the private key on disk, so a stolen key file is useless without it. Use one.

So that you don't have to type the passphrase on every connection, load the key into **ssh-agent** once:

```bash
ssh-add ~/.ssh/id_ed25519                          # Linux: once per session
ssh-add --apple-use-keychain ~/.ssh/id_ed25519     # macOS: remembered in the Keychain
```

### Tips

- **Several servers or keys:** add a `Host` block to `~/.ssh/config` with `HostName`, `User` and `IdentityFile`, then just run `ssh myserver`.
- **Permissions matter:** `sshd` ignores your key if the files are too open. Use `chmod 700 ~/.ssh` and `chmod 600 ~/.ssh/authorized_keys` on the server, and `chmod 600 ~/.ssh/id_ed25519` on your machine.
- **Turn off password login** on the server once keys work: `PasswordAuthentication no` in `/etc/ssh/sshd_config`. Keep one session open while you test, so you can't lock yourself out.
- **Something doesn't work?** `ssh -v user@server` shows which keys are tried and why they are refused.
- **Many servers and users?** Copying keys everywhere doesn't scale, and the keys never expire. See [SSH Certificates](#ssh-certificates-short-lived-access).

### Try it in the lab

Use the same [lab server](#try-it-on-the-lab-server) as in the previous section. It accepts both a password and keys. Run these from the repo folder:

**1. Start the server** (if it isn't running yet)

```bash
docker compose up -d
```

**2. Create a key pair.** Use a separate file (`./lab_key`) so your own `~/.ssh/id_ed25519` stays untouched. Press Enter twice for no passphrase (fine for a lab):

```bash
ssh-keygen -t ed25519 -f ./lab_key
```

**3. Try the key: it doesn't work yet.** The server doesn't know your public key, so it falls back to asking for the password. Press `Ctrl+C`:

```bash
ssh -F ssh_config -i ./lab_key remote-server
# user@localhost's password:     <- Ctrl+C
```

**4. Copy the public key to the server.** This is the last time you type the password (`password`):

```bash
ssh-copy-id -F ssh_config -i ./lab_key remote-server
```

**5. Log in again: no password.**

```bash
ssh -F ssh_config -i ./lab_key remote-server
```

**6. Look at what changed on the server.** Your public key is now in `authorized_keys`. It is the same line as in `./lab_key.pub`:

```bash
ssh -F ssh_config -i ./lab_key remote-server cat .ssh/authorized_keys
cat ./lab_key.pub
```

The key is stored inside the server's container. If you recreate it (`docker compose down` and `up` again), repeat step 4.

## SSH Tunneling (SSH Port Forwarding)

There are three types:

- **Local Port Forwarding**
- **Remote Port Forwarding**
- **Dynamic Port Forwarding**

### Local Port Forwarding

Use this when a service runs on a remote server and its port is not exposed to the outside, but you want to use it on your own machine as if it were local.

**Example:** PostgreSQL runs on a remote server and only accepts local connections. You want to open it from your machine with a tool like DBeaver at `localhost:5432`:

```bash
ssh -L 5432:localhost:5432 user@remote-server
```

![Local port forwarding](docs/images/local-port-forwarding.svg)

### Remote Port Forwarding (Reverse SSH Tunneling)

Use this when you want to publish a local service on a remote server so that others can reach it.

**Example:** You are developing a service on your machine, available at `localhost:3000`. You want your teammates to reach it through a remote server at `remote-server:8080`.

**Solution:** expose the service's port on the remote server with a reverse SSH tunnel:

```bash
ssh -N -R 8080:localhost:3000 user@remote-server
```

**The catch:** by default the service is only available on the remote server's `localhost`, so teammates would have to SSH into that server themselves.

![Remote port forwarding: default](docs/images/remote-port-forwarding.svg)

#### Option 1: Direct access through the server

Run the reverse tunnel on all of the remote server's interfaces:

```bash
ssh -N -R 0.0.0.0:8080:localhost:3000 user@remote-server
```

For this to work, `GatewayPorts` must be enabled in the server's SSH config (`/etc/ssh/sshd_config`), and the firewall must allow port `8080`:

```
GatewayPorts clientspecified
```

![Remote port forwarding: option 1](docs/images/remote-port-forwarding-option1.svg)

#### Option 2: Local access on each teammate's machine

Teammates can reach the service at `localhost:8080` on their own machines with a local port forward:

```bash
ssh -L 8080:localhost:8080 user@remote-server
```

![Remote port forwarding: option 2](docs/images/remote-port-forwarding-option2.svg)

### Dynamic Port Forwarding

Use this when you want to reach *many* hosts and ports that only the remote server can see, without a separate tunnel for each one. SSH starts a local SOCKS proxy, and every connection sent through it leaves from the remote server.

**Example:** the remote server's private network has internal web services that you want to open from your machine:

```bash
ssh -N -D 1080 user@remote-server
```

Then point a browser or tool at the SOCKS5 proxy `localhost:1080`:

```bash
curl --socks5-hostname localhost:1080 http://intranet:8000
```

`--socks5-hostname` makes the remote server resolve the hostname too, so internal DNS names work.

![Dynamic port forwarding](docs/images/dynamic-port-forwarding.svg)

---

## Hands-on lab (Docker Compose)

The lab simulates the scenarios above on your machine.

| Service         | Plays the role of                         | Reachable from your machine?          |
|-----------------|-------------------------------------------|---------------------------------------|
| `remote-server` | The remote server (OpenSSH)               | Yes, SSH only, at `localhost:2222`    |
| `postgres`      | PostgreSQL on the remote server           | No, only on the remote's `localhost`  |
| `web`           | Your local dev service (Python)           | Yes, at `localhost:3000`              |
| `intranet`      | A private service in the remote network   | No                                    |
| `teammate`      | A teammate's machine in the remote network| Use `docker compose exec`             |

Credentials (lab only, do not use them anywhere else):

- SSH: `user` / `password`
- PostgreSQL: user `demo`, password `demo`, database `demo` (sample tables: `servers`, `users`)

### Start

```bash
docker compose up -d --build
docker compose ps
```

The included [`ssh_config`](ssh_config) file maps the name `remote-server` to `localhost:2222`, so the lab commands look like the examples above. Use it with `-F ssh_config` from the repo root.

> [!NOTE]
> Every `ssh` command in this lab asks for a password. The SSH password is **`password`** (user `user`). To stop typing it, [set up a key](#try-it-in-the-lab).

### SSH flags used in this lab: `-F`, `-N` and `-f`

| Flag | Meaning | Why we use it |
|------|---------|---------------|
| `-F ssh_config` | Read settings from this config file instead of `~/.ssh/config` | Lets the lab use the short name `remote-server` |
| `-N` | Do not run a remote command or open a shell | We only want the tunnel, not a login |
| `-f` | Go to the background after you enter the password | Gives the terminal back while the tunnel keeps running |

#### `-F`: use a specific config file

The lab server is really at `localhost:2222` with user `user`. Without a config file, every command would need all of that:

```bash
ssh -p 2222 -N -L 15432:localhost:5432 user@localhost
```

The repo's [`ssh_config`](ssh_config) holds those details under the name `remote-server`:

```
Host remote-server
    HostName localhost
    Port 2222
    User user
```

`-F ssh_config` tells `ssh` to read that file. The lab commands then look the same as the real-world examples at the top of this README. The file also turns off host key checking, because the lab server gets a new host key each time the image is rebuilt.

`-F` replaces `~/.ssh/config` instead of adding to it, so your personal SSH settings do not affect the lab. For your real servers you don't need `-F`: put a `Host` block in `~/.ssh/config` and `ssh` reads it automatically.

#### `-N`: tunnel only, no shell

By default, `ssh` logs you in and opens a shell on the server. For port forwarding we don't need a shell; we only need the connection to stay open so it can carry the tunnel. With `-N`, `ssh` runs no remote command at all.

So after you type the password, the command prints nothing and seems stuck. That is expected: the tunnel works for as long as the command runs, and `Ctrl+C` closes it. It also means you can't type a command on the server by mistake in the window that holds the tunnel.

#### `-f`: run the tunnel in the background

With only `-N`, the tunnel keeps a terminal busy. Add `-f` and `ssh` asks for the password first, then moves to the background and gives you the prompt back:

```bash
ssh -F ssh_config -f -N -L 15432:localhost:5432 remote-server
psql -h localhost -p 15432 -U demo   # same terminal
```

`-f` asks for the password *before* it goes to the background. Putting the command in the background with `&` instead doesn't work well, because it can't ask for the password from there.

There is no `Ctrl+C` for a background tunnel. Stop it by matching its command line:

```bash
pkill -f "15432:localhost:5432"
```

> [!TIP]
> Add `-o ExitOnForwardFailure=yes` when you use `-f`. If the port can't be opened (for example, it is already in use), `ssh` then exits with an error. Without it, `ssh` may stay in the background with no working tunnel.

### 1. Local port forwarding: reach the remote PostgreSQL

The database is not reachable from outside:

```bash
docker compose exec teammate psql -h remote-server -U demo   # Connection refused
```

Open a tunnel (port `15432` is used here in case you already run PostgreSQL locally on `5432`):

```bash
ssh -F ssh_config -N -L 15432:localhost:5432 remote-server
# user@localhost's password:   <- type: password
```

After you enter the password, the command prints nothing and keeps running (`-N` means no remote shell). That is expected: the tunnel stays open until you press `Ctrl+C`. Add `-f` to run it in the background instead (see above).

In another terminal, or in DBeaver, connect to `localhost:15432` (user `demo`, password `demo`, database `demo`):

```bash
psql -h localhost -p 15432 -U demo -c 'SELECT * FROM servers;'
```

### 2. Remote port forwarding: share your dev service

Your dev service runs at `http://localhost:3000`:

```bash
curl localhost:3000
```

**Default (loopback only):** a teammate cannot reach it directly.

```bash
ssh -F ssh_config -N -R 8080:localhost:3000 remote-server
docker compose exec teammate curl -m3 http://remote-server:8080   # fails
```

**Option 1: bind on all interfaces** (the lab's `sshd_config` already has `GatewayPorts clientspecified`):

```bash
ssh -F ssh_config -N -R 0.0.0.0:8080:localhost:3000 remote-server
docker compose exec teammate curl http://remote-server:8080       # works
```

**Option 2: the teammate opens a local forward** (works with either tunnel above):

```bash
docker compose exec teammate sh
# inside the teammate container (the password is "password"):
ssh -f -N -L 8080:localhost:8080 remote-server
curl localhost:8080
```

To try other `GatewayPorts` values (`no`, `yes`), edit [`remote-server/sshd_config`](remote-server/sshd_config) and run `docker compose restart remote-server`.

### 3. Dynamic port forwarding: SOCKS proxy into the private network

The `intranet` service is not reachable from your machine:

```bash
curl -m3 http://intranet:8000   # fails
```

Start a SOCKS proxy through the remote server:

```bash
ssh -F ssh_config -N -D 1080 remote-server
curl --socks5-hostname localhost:1080 http://intranet:8000   # works
```

You can also set `localhost:1080` as a SOCKS5 proxy in your browser and open `http://intranet:8000`.

### Clean up

```bash
docker compose down
```

### Notes

- `postgres` uses `network_mode: service:remote-server` and `listen_addresses=localhost`, so it shares the remote server's network stack and listens only on its loopback. That is the "only reachable locally on the server" setup.
- The SSH host key changes each time the image is rebuilt. That is why the lab `ssh_config` turns off host key checking. Never do this for real servers.

---

## SSH Certificates (short-lived access)

With normal SSH keys, every server needs your public key in `authorized_keys`, and that access never expires. When someone leaves the team or a laptop is stolen, you have to find and remove the key on every server.

With **SSH certificates**, a **Certificate Authority (CA)** signs your public key for a short time, for example 10 minutes. Servers don't keep a list of users. They trust one thing: the CA's public key.

![SSH certificates](docs/images/ssh-certificates.svg)

| Piece | What it is | Where it lives |
|-------|------------|----------------|
| User CA key | Key pair that signs **user** keys | Private key: only on the CA. Public key: on every server |
| Your key pair | A normal SSH key, e.g. `id_ed25519` | Your machine. Only the public key is sent to the CA |
| User certificate | Your public key + identity + principals + validity time, signed by the CA | `id_ed25519-cert.pub`, next to your key |
| Principal | A name in the certificate that a server maps to a Unix account | In the certificate, and in the server's principals file |
| Host CA key | Key pair that signs **server** keys | Private key: on the CA. Public key: in clients' `known_hosts` |
| KRL | Key Revocation List: certificates blocked before they expire | On every server |

### 1. The CA signs your public key

You send only your **public** key. The CA checks who you are (in real setups usually through SSO), then signs:

```bash
ssh-keygen -s ca_user_signing_key -I alice -n alice,ops -V +10m id_ed25519.pub
# creates id_ed25519-cert.pub
```

| Flag | Meaning |
|------|---------|
| `-s ca_user_signing_key` | Sign with the CA's private key |
| `-I alice` | Key ID: a label that appears in the server's logs for every login |
| `-n alice,ops` | Principals: who this certificate may log in as |
| `-V +10m` | Valid from now for 10 minutes |
| `-z 42` | (optional) Serial number, used for revocation |
| `-O no-agent-forwarding` | (optional) Remove a permission; `-O source-address=10.0.0.0/8` limits where it works from |

Look inside a certificate with `ssh-keygen -L -f id_ed25519-cert.pub`. When you connect, `ssh` uses `id_ed25519-cert.pub` automatically if it sits next to `id_ed25519`.

### 2. The server trusts the CA

On the server, in `/etc/ssh/sshd_config`:

```
TrustedUserCAKeys        /etc/ssh/ca_user_signing_key.pub
AuthorizedPrincipalsFile /etc/ssh/principals/%u
```

`/etc/ssh/principals/deploy` contains `ops`, so anyone with a valid certificate that has the principal `ops` can log in as `deploy`. You can turn off `authorized_keys` and passwords completely.

When you connect, `sshd` checks that:

1. the certificate is signed by a trusted CA,
2. it has a principal allowed for that account,
3. the current time is inside its validity window,
4. it is not revoked.

### 3. What "10 minutes" means

![Certificate lifetime](docs/images/ssh-certificates-timeline.svg)

The certificate is checked **only when a session starts**. After 10 minutes, no *new* session can start, but a session that is already open keeps running.

> [!WARNING]
> SSH connection multiplexing (`ControlMaster`) opens new sessions over an existing connection, and they are not checked again. If you rely on short certificates, keep `ControlPersist` short or turn multiplexing off.

### 4. Host certificates: trust servers without the "unknown host" prompt

The same idea works the other way. The CA signs each **server's** host key, and the server presents that certificate:

```bash
# on the CA
ssh-keygen -s ca_host_signing_key -I web-01 -h -n web-01,web-01.example.com -V +30d ssh_host_ed25519_key.pub
```
```
# server: /etc/ssh/sshd_config
HostCertificate /etc/ssh/ssh_host_ed25519_key-cert.pub
```
```
# clients: ~/.ssh/known_hosts (one line for all servers)
@cert-authority *.example.com ssh-ed25519 AAAA...host-ca-public-key...
```

Clients then trust every server signed by the host CA, with no "The authenticity of host ... can't be established" prompt. A server with a fake identity is rejected.

### 5. Revocation

To block a certificate before it expires, put it in a **KRL** (Key Revocation List) and point the servers to it:

```bash
echo "serial: 42" > revoke.txt
ssh-keygen -k -f revoked.krl -s ca_user_signing_key.pub revoke.txt   # build the KRL
ssh-keygen -Q -f revoked.krl id_ed25519-cert.pub          # check a certificate
```
```
# server: /etc/ssh/sshd_config
RevokedKeys /etc/ssh/revoked.krl
```

`sshd` reads the file on every login, so you don't need to restart it, but you do need to deliver the new file to every server. If the file is missing or unreadable, `sshd` refuses all public key logins.

With short-lived certificates, revocation is a safety net for the few minutes a certificate is still valid. With long-lived certificates, you can't do without it.

### Try it

The [`certificates/`](certificates/) folder has a working setup: a CA written in Go, a server that accepts only its certificates, and a client CLI. It also includes 22 automated tests covering expiry, principals, revocation and host certificates. The 10-minute limit is configurable, globally and per user:

```bash
cd certificates
docker compose up -d --build
docker compose exec client sh
ssh-cert trust                  # trust the host CA
ssh-cert login -u alice         # password: alice-pass  -> 10-minute certificate (USER_CERT_MAX_TTL in .env)
ssh alice@cert-server
```

See the [certificates lab README](certificates/README.md) for the full walkthrough.
