CREATE TABLE servers (
    id          SERIAL PRIMARY KEY,
    hostname    TEXT NOT NULL,
    ip_address  INET NOT NULL,
    role        TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO servers (hostname, ip_address, role) VALUES
    ('web-01',   '10.0.0.11', 'web'),
    ('web-02',   '10.0.0.12', 'web'),
    ('db-01',    '10.0.0.21', 'database'),
    ('cache-01', '10.0.0.31', 'cache'),
    ('bastion',  '10.0.0.2',  'jump-host');

CREATE TABLE users (
    id        SERIAL PRIMARY KEY,
    username  TEXT UNIQUE NOT NULL,
    email     TEXT NOT NULL,
    is_admin  BOOLEAN NOT NULL DEFAULT false
);

INSERT INTO users (username, email, is_admin) VALUES
    ('alice', 'alice@example.com', true),
    ('bob',   'bob@example.com',   false),
    ('carol', 'carol@example.com', false);
