---
description: Put the Croncrow server behind HTTPS with Caddy, nginx or Traefik. Ready-made configurations for Docker Compose.
---

# Reverse proxy

The Croncrow server speaks plain HTTP on port 8080. Put it behind a reverse
proxy that handles TLS: agents refuse to send their key and your jobs' output
over plain HTTP.

In every example below, replace `croncrow.example.com` with your own domain,
whose DNS record points at the machine running the proxy. Agents must be able
to reach that address.

## Caddy

Caddy gets and renews a Let's Encrypt certificate on its own.

```txt
# Caddyfile
croncrow.example.com {
	reverse_proxy 127.0.0.1:8080
}
```

With Docker Compose, both in the same file:

```yaml
services:
  croncrow:
    image: achedon12/croncrow:latest
    restart: unless-stopped
    volumes:
      - croncrow-data:/data

  caddy:
    image: caddy:2
    restart: unless-stopped
    ports:
      - "80:80"
      - "443:443"
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile:ro
      - caddy-data:/data

volumes:
  croncrow-data:
  caddy-data:
```

and in the `Caddyfile`, `reverse_proxy croncrow:8080` instead of
`127.0.0.1:8080`.

## nginx

With a certificate you already have (from certbot, for example):

```nginx
server {
    listen 443 ssl;
    listen [::]:443 ssl;
    http2 on;
    server_name croncrow.example.com;

    ssl_certificate     /etc/letsencrypt/live/croncrow.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/croncrow.example.com/privkey.pem;

    # Agents send job output in batches: allow more than nginx's 1 MB default.
    client_max_body_size 16m;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}

server {
    listen 80;
    listen [::]:80;
    server_name croncrow.example.com;
    return 301 https://$host$request_uri;
}
```

Run the server with its port published on the loopback interface only:
`-p 127.0.0.1:8080:8080`.

## Traefik

With Traefik already running in Docker, with an entry point named `websecure`
and a certificate resolver named `letsencrypt`:

```yaml
services:
  croncrow:
    image: achedon12/croncrow:latest
    restart: unless-stopped
    volumes:
      - croncrow-data:/data
    networks:
      - traefik
    labels:
      - traefik.enable=true
      - traefik.http.routers.croncrow.rule=Host(`croncrow.example.com`)
      - traefik.http.routers.croncrow.entrypoints=websecure
      - traefik.http.routers.croncrow.tls.certresolver=letsencrypt
      - traefik.http.services.croncrow.loadbalancer.server.port=8080

networks:
  traefik:
    external: true

volumes:
  croncrow-data:
```

No port is published: Traefik reaches the container over the shared network.

## Checking it

```bash
curl -fsS https://croncrow.example.com/api/health
```

answers when the server is reachable through the proxy. Run it from one of the
hosts you want to monitor, to check that they can reach it too.

## Private networks

If the server is only reachable inside your network (a VPN, a LAN), HTTPS is
still recommended: an internal certificate authority, or Caddy's
`tls internal`, works as long as the agents' hosts trust the certificate. For a
quick test, `insecure: true` in an agent's configuration allows `http://`; see
[Security model](./security.md#tls).
