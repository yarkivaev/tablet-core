# tablet-core

A local reference implementation for enrolling tablets without ADB, assigning a profile and observing application health. The server uses Go. The Java client can be called from a native Android host, including a host that embeds a WebView or exposes a Flutter platform channel.

## Try it

Use Go 1.23+, a JDK 17+, Maven with its default local repository, and Make on macOS or Linux.

```sh
make test-fast
```

The test starts a temporary loopback server and runs [a Java example](examples/Smoke.java) through enrollment, approval, heartbeat and a Prometheus scrape. The example acts as both clients for testing. Never ship its administrator logic in a tablet app.

To run the API manually on 127.0.0.1:8787, use the following commands in one shell.

```sh
export TABLET_ADMIN_TOKEN="$(openssl rand -hex 32)"
make run
```

## Protocol

Use JSON and an Authorization header with a Bearer token. The server returns a per-installation token during enrollment. Only the local administrator uses TABLET_ADMIN_TOKEN.

| Request | Caller | Behavior |
| --- | --- | --- |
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

This development server binds to loopback and stores up to 256 installations in memory. Restarting it loses all assignments. Use synthetic data only. Production work includes persistent enrollment, device-bound credentials, rate limiting, TLS, separate read-only monitoring access, admin permissions and audit, bounded offline queues and configuration caching. There is no management UI, MDM dependency, live log collector or dashboard bundled here.
