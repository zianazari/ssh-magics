# SSH Magics

Cool things you can do with SSH, plus a small Docker lab to try each one yourself.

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
> Every `ssh` command in this lab asks for a password. The SSH password is **`password`** (user `user`).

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

After you enter the password, the command prints nothing and keeps running (`-N` means no remote shell). That is expected: the tunnel stays open until you press `Ctrl+C`.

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
