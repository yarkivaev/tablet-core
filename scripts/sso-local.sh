#!/bin/bash
# Prepare an isolated development portal with two synthetic identities.
set -eu
umask 077
mkdir -p .local
chmod 700 .local
cd .local
for key in proxy-secret metrics-token storage-key admin-password viewer-password; do
    if [ ! -s "$key" ]; then openssl rand -hex 32 > "$key"; fi
done
if [ ! -s tls.crt ]; then mkcert -key-file tls.key -cert-file tls.crt tablet.localhost; fi
printf 'proxy_set_header X-Tablet-Proxy-Secret "%s";\n' "$(cat proxy-secret)" > proxy-secret.conf
cat > nginx.conf <<NGINX
daemon off;
worker_processes 1;
pid "$PWD/nginx.pid";
error_log "$PWD/nginx.log";
events {}
http {
    access_log off;
    server {
        listen 127.0.0.1:9443 ssl;
        server_name tablet.localhost;
        if (\$http_host != "tablet.localhost:9443") { return 400; }
        ssl_certificate "$PWD/tls.crt";
        ssl_certificate_key "$PWD/tls.key";
        include "$PWD/../deploy/nginx.conf";
    }
}
NGINX
cat > configuration.yml <<YAML
server:
  address: tcp://127.0.0.1:19091/auth
authentication_backend:
  password_reset:
    disable: true
  file:
    path: "$PWD/users.yml"
    password:
      algorithm: bcrypt
access_control:
  default_policy: deny
  rules:
    - domain: tablet.localhost
      policy: one_factor
session:
  cookies:
    - domain: tablet.localhost
      authelia_url: https://tablet.localhost:9443/auth
      default_redirection_url: https://tablet.localhost:9443/
storage:
  encryption_key: "$(cat storage-key)"
  local:
    path: "$PWD/authelia.sqlite"
notifier:
  filesystem:
    filename: "$PWD/notifications.log"
YAML
echo 'users:' > users.yml
for user in admin viewer; do
    group=readers
    if [ "$user" = admin ]; then group=tablet-admins; fi
    digest=$(htpasswd -niBC 12 "$user" < "$user-password" | cut -d: -f2)
    cat >> users.yml <<YAML
  $user:
    displayname: "Local $user"
    password: '$digest'
    email: "$user@example.invalid"
    groups: [$group]
YAML
done
nginx -t -e "$PWD/nginx.log" -p "$PWD/" -c "$PWD/nginx.conf"
./authelia config validate --config configuration.yml
