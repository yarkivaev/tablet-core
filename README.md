# tablet-core

A local reference implementation for enrolling tablets without ADB, assigning a profile and observing application health. The server uses Go. The Java client can be called from a native Android host, including a host that embeds a WebView or exposes a Flutter platform channel.

## Try it

Use Go 1.23+, a JDK 17+, Maven with its default local repository, PostgreSQL 14+ (including `initdb` and `pg_ctl`), OpenSSL and Make. Run as an ordinary user.

```sh
make test-fast
make dev
```

The tests create a temporary private PostgreSQL cluster, exercise the registry and run [a Java client](examples/Smoke.java). Keep the example's administrator logic outside the tablet app.

`make dev` runs the server at [127.0.0.1:8787](http://127.0.0.1:8787/) and manages a persistent cluster under `.local/pg`. PostgreSQL only listens on a private Unix socket. Keep the checkout on a private filesystem. In a second terminal on macOS run `make admin` to copy the administrator key to the clipboard and open the browser. Paste the key to sign in. On other platforms use the key from `.local/admin-token`. Reloading the page ends the browser session. Stop the foreground server with Ctrl+C and run `make stop-db` to stop PostgreSQL. Restart with `make dev` to reuse assignments.

For an existing database, set `TABLET_DATABASE_URL` to a PostgreSQL DSN for a dedicated database and `TABLET_ADMIN_TOKEN` to a random secret of at least 32 characters, then run `make run`. The server creates `tablet_installations` on startup.

## Pair a tablet

1. Launch a client configured to use this registry. The Android emulator reaches the host at `http://10.0.2.2:8787`. Use this HTTP endpoint only with synthetic data in local development.
2. Select **Подключить планшет**. Enter the 12-character code displayed on the device, a unique name such as `tablet-01`, and a profile such as `line-1`. The registry does not validate profiles against the application's workplace catalog.
3. Check the device's profile and wait for the first heartbeat. The admin view polls every five seconds.
4. Use **Настроить** to change the desired profile or **Отозвать доступ** to revoke this installation. A new enrollment requires approval again. Revocation invalidates registry access, independently of the application's own user sessions.

## Protocol

Use JSON and an Authorization header with a Bearer token. The server returns a per-installation token during enrollment. Only the local administrator uses TABLET_ADMIN_TOKEN.

| Request | Caller | Behavior |
| --- | --- | --- |
| GET /v1/admin/devices | Admin | List approved devices, last contact, current screen and count of unexpired pairing requests. |
| POST /v1/enroll | New installation | Returns token and a single-use code valid for five minutes. Display only the code. |
| GET /v1/me | Installation | Returns 202 while pending, then a device name, profile and revision. |
| PUT /v1/admin/devices/demo-1 | Admin | Send `{"code":"<displayed-code>","profile":"line-a"}` to approve. Omit code to change an assigned profile. |
| POST /v1/heartbeat | Installation | Send `{"screen":"overview","responsive":true,"action":"opened"}`. Action is optional. Returns current configuration. |
| DELETE /v1/admin/devices/demo-1 | Admin | Invalidates the installation token and removes the device. |
| GET /metrics | Admin | Returns Prometheus text metrics for assigned devices. |

Use a small fixed vocabulary for screen and action names. Never send typed input, identifiers of people, passwords or free-form logs. Action events go to stdout as JSON. After 90 seconds without a heartbeat the online metric becomes zero and stale screen and responsiveness samples disappear.

## Integration boundary

The host calls the [Java transport](sdk/src/main/java/io/github/yarkivaev/tablet/Tablet.java) off the UI thread. It owns credential storage, heartbeat scheduling, measuring UI responsiveness and mapping a profile to a permitted local interface. Keep credentials inside the native host. Send only app-level events from web or Flutter code. The demo does not implement these adapters.

## Scope

This loopback development server stores hashed installation credentials and pairing codes in PostgreSQL. Pending registrations expire after five minutes and are capped at 256. The local administrator key also grants access to metrics. Production deployment still needs individual admin identities, separate monitoring credentials, TLS, rate limiting, device-bound credentials and audited changes. The service emits JSON events on stdout and exposes Prometheus metrics. No external collector is required for the demo.
