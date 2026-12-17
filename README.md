# tablet-core

A local reference implementation for enrolling tablets without ADB, assigning a profile and observing application health. The server uses Go. The Java client can be called from a native Android host, including a host that embeds a WebView or exposes a Flutter platform channel.

## Try it

Use Go 1.23+, a JDK 17+, Maven with its default local repository, PostgreSQL 14+ (including `initdb` and `pg_ctl`), OpenSSL and Make. Run as an ordinary user.

```sh
make test-fast
make dev
```

The tests create a temporary private PostgreSQL cluster, exercise the registry and run [a Java client](examples/Smoke.java). Keep the example's administrator logic outside the tablet app.

### Local Authelia login

On macOS, `make dev` starts native PostgreSQL, the registry, Authelia and Nginx. It requires Git, curl, nginx with auth_request, htpasswd, mkcert with an already trusted development CA and a browser that resolves tablet.localhost to loopback. The initial build downloads pinned Authelia sources and web assets and may download a newer Go toolchain. PostgreSQL uses a private Unix socket under `.local`. Keep this directory private. Stop the foreground processes with Ctrl+C and run `make stop-db` to stop PostgreSQL. Restarting preserves assignments.

Open [Tablet Core](https://tablet.localhost:9443/) or run `make admin` in a second terminal. The local Authelia user `admin` belongs to `tablet-admins`. Its generated password is in `.local/admin-password`. The user `viewer` has no registry permissions. Its password is in `.local/viewer-password`. These local accounts are independent of any corporate identity provider. Use [/auth/logout](https://tablet.localhost:9443/auth/logout) to end either session.

### Trusted proxy integration

Set `AUTH_MODE=forward_auth`, `ADMIN_GROUP`, `TABLET_PUBLIC_ORIGIN` (HTTPS origin without trailing slash), `TABLET_PROXY_SECRET` (random, at least 32 characters) and `TABLET_DATABASE_URL`. The server listens on loopback. Use a dedicated admin origin with the portal mounted under `/auth/`. The [Nginx example](deploy/nginx.conf) uses Authelia's auth-request endpoint. Configure the TLS virtual host to accept only the expected host. The private proxy-secret.conf include supplies X-Tablet-Proxy-Secret to the registry. Never expose it to browsers. The proxy discards incoming identity headers and sets Remote-User and Remote-Groups from the authorization response. The registry checks exact group membership on every admin call and requires the configured origin and X-Tablet-Request header for writes. A separate `TABLET_METRICS_TOKEN` enables loopback monitoring. Leaving it unset disables scraping.

For isolated development without SSO, `make dev-token` explicitly runs the original loopback token UI at http://127.0.0.1:8787/ using `.local/admin-token`. Stop the SSO stack first. This key cannot authorize administration in forward_auth mode.

For an existing database, set `TABLET_DATABASE_URL` to a PostgreSQL DSN for a dedicated database, configure authentication as above, then run `make run`. The server creates `tablet_installations` on startup.

## Pair a tablet

1. Launch a client configured to use this registry. The Android emulator reaches the host at `http://10.0.2.2:8787`. Use this HTTP endpoint only with synthetic data in local development.
2. Select **Подключить планшет**. Enter the 12-character code displayed on the device, a unique name such as `tablet-01`, and a profile such as `line-1`. The registry does not validate profiles against the application's workplace catalog.
3. Check the device's profile and wait for the first heartbeat. The admin view polls every five seconds.
4. Use **Настроить** to change the desired profile or **Отозвать доступ** to revoke this installation. A new enrollment requires approval again. Revocation invalidates registry access, independently of the application's own user sessions.

## Protocol

The tablet receives its own bearer token during enrollment. Browser administration uses the Authelia session through Nginx.

| Request | Caller | Behavior |
| --- | --- | --- |
| GET /v1/admin/devices | Admin | List approved devices, last contact, current screen and count of unexpired pairing requests. |
| POST /v1/enroll | New installation | Returns token and a single-use code valid for five minutes. Display only the code. |
| GET /v1/me | Installation | Returns 202 while pending, then a device name, profile and revision. |
| PUT /v1/admin/devices/demo-1 | Admin | Send `{"code":"<displayed-code>","profile":"line-a"}` to approve. Omit code to change an assigned profile. |
| POST /v1/heartbeat | Installation | Send `{"screen":"overview","responsive":true,"action":"opened"}`. Action is optional. Returns current configuration. |
| DELETE /v1/admin/devices/demo-1 | Admin | Invalidates the installation token and removes the device. |
| GET /metrics | Monitoring | Returns Prometheus text metrics for assigned devices. |

Use a small fixed vocabulary for screen and action names. Never send typed input, identifiers of people, passwords or free-form logs. Action events go to stdout as JSON. After 90 seconds without a heartbeat the online metric becomes zero and stale screen and responsiveness samples disappear.

## Integration boundary

The host calls the [Java transport](sdk/src/main/java/io/github/yarkivaev/tablet/Tablet.java) off the UI thread. It owns credential storage, heartbeat scheduling, measuring UI responsiveness and mapping a profile to a permitted local interface. Keep credentials inside the native host. Send only app-level events from web or Flutter code. The demo does not implement these adapters.

## Scope

This loopback development server stores hashed installation credentials and pairing codes in PostgreSQL. Pending registrations expire after five minutes and are capped at 256. The local Authelia demo uses synthetic accounts and a private device endpoint. Before production deployment, configure the real identity provider, device TLS, rate limits, credential storage and audited changes.

### Android and central deployment

The dependency-free Android adapter lives in android/TabletRegistry.java. Both applications vendor the same source and send X-Tablet-App during enrollment (fact or scada). The application is bound to the pairing code. A profile is the workplace or machine ID. The next heartbeat acknowledges the revision applied on the device. An active operator can defer a new workplace until logout. SCADA only opens machines compiled from the HMI DSL and a server chosen from TABLET_HMI_ORIGINS. Kiosk operation requires device-owner policy. Unknown machines are blocked.

With a green main commit, run deploy/central.sh using Go, GitHub CLI, glab, kubectl and crane on PATH. It uploads the Linux executable as an OCI layer to the private registry, pins its digest, provisions a retained PostgreSQL volume and generates separate credentials once. No runtime or cluster credentials are bundled. Use the existing central context. The gateway at /tablets/ checks the session with Authelia on each admin request and accepts only the admins group. API clients use /tablets/v1/. The metrics endpoint requires the distinct metrics bearer token. For rollback use kubectl --context central -n scada-prod-apps rollout undo deployment/tablet-core, or remove the new ingress on first deployment. Retain the PVC and Secret. Back up PostgreSQL before relying on it for production assignments.

### Обновление экрана

В реестре выберите «Обновить страницу» для SCADA или «Обновить экран» для ОК.
Требуется клиент с поддержкой команд и подтверждённым назначением. В отсутствие
связи запрос остаётся в очереди. Ожидаемая сборка используется для сверки,
установка APK и публикация веб-интерфейса выполняются отдельно.
ОК обновляет данные во Flutter, SCADA перечитывает тот же URL в WebView.
Время готовности берётся на сервере при получении подтверждения клиента.

POST к `v1/admin/devices/{id}/reload` принимает текущие cursor и revision из
реестра. Изменение cursor атомарно. Повтор старого запроса возвращает 409.
Устройство получает reload в ответ на heartbeat и возвращает command с тем же
идентификатором, outcome, apk, build и ready. Промежуточные состояния form,
dirty, sending, unknown и loading сохраняют команду. Только done с готовой
сборкой или error завершают её. Содержимое полей ввода не передаётся.

The registry exposes approved destinations by app in the admin response under
`servers`. Select one in **Сервер приложения**. Set `TABLET_FACT_SERVERS` to a
comma-separated list of trusted HTTPS URLs ending in /fact. The first entry
is the fallback for legacy registrations. Keep that default stable. The SSO
portal must be mounted at /auth on each origin. For SCADA set
`TABLET_HMI_ORIGINS` to the trusted HMI origins. Changing a device destination
does not change its registry endpoint or transport credentials.

### Настройка формы без сборки

В разделе «Поля и серверы» выберите приложение. Добавьте доверенные адреса
и поля с постоянными ключами. Для каждого поля доступны тип, название,
обязательность и значение по умолчанию. Для списка задайте допустимые варианты.
Схема хранится в PostgreSQL, сохраняется с проверкой ревизии и не меняет
уже выданные конфигурации. Значения по умолчанию подставляются в форме при
редактировании. Проверьте значения перед сохранением карточки планшета.

Новый адрес можно ввести в самой карточке с явным подтверждением доверия.
ОК принимает HTTPS с путём /fact. SCADA принимает HTTPS или частный IPv4
с HTTP без пути. Удаление адреса из подсказок не отзывает активные назначения.
Прежде чем вывести сервер из эксплуатации, переназначьте его планшеты.

Администратор читает forms через GET /v1/admin/devices и сохраняет форму через
PUT /v1/admin/forms/{app}. Типы дополнительных параметров — text, number,
boolean, select. Клиент получает объект options.values с типизированными
значениями при синхронизации. Не храните в нём секреты. Клиент должен знать,
как применить соответствующие ключи. Поля протокола регистрации и базовые
ограничения на адреса не меняются через конструктор.

### Review a registration without reading the screen

Open the Authelia-protected register. An unassigned installation appears for five minutes. Compare the model, local IP, app, Android version, display size and timestamps with your independent MDM inventory after a targeted installation. These client hints are unverified. The connection address may be a proxy. Never approve an unexpected or ambiguous request. No serial number, MAC, Android ID, token or pairing code is displayed.

An authorized administrator can use **Назначить** after the tablet polls and within 45 seconds of its last contact. The existing assignment endpoint accepts a one-use `request` UUID instead of `code`; it checks the application and expiry atomically. **Отклонить** deletes only that pending request. Expired codes can be renewed by the updated Android adapter. A rejection or revocation requires explicit action on the tablet. Older clients can still pair by code.

### Обновление киоска через DSL и MDMesh

1. Обновляйте по одному устройству после завершения ввода оператором. Для SCADA выберите одну цель в `plant/hmi/registry.yaml`, проверьте привязку к устройству MDMesh, отдельный профиль, отключённое автообновление, подпись и SHA-256 APK из проверенной сборки. Сначала просмотрите план `registryRollout` без применения. При изменении других приложений или устройств остановитесь.
2. Примените план для этой цели и дождитесь `app.install DONE` для нужной версии. Проверьте новую заявку или свежий отчёт уже зарегистрированного клиента. Сам по себе флаг `kioskActive` не подтверждает запуск приложения.
3. Если отчёта нет и во время этой замены APK возникло событие `kioskCrashLoop`, проверьте, что устройство всё ещё в том же выделенном киоске. Один раз отправьте через MDMesh команду `kiosk.enter` только этому устройству. Для SCADA сохраните режим `single`, пакет `ru.svsokol.scada.hmi`, список разрешённых приложений, ограничения и параметры выхода с паролем из действующего профиля. Не выводите пароль в лог. MDMesh 0.4.0 может пропустить идентичную команду, поэтому измените только фон заставки `theme.backgroundColor` на другой согласованный цвет, например `#F4F6F9`. Синхронизируйте устройство и дождитесь `kiosk.enter DONE`. При повторной блокировке или отсутствии связи остановитесь. Не выходите из киоска и не сбрасывайте данные.
4. Для первой регистрации сверьте заявку с MDMesh по правилам выше и назначьте рабочее место. При обычном обновлении сохраните существующее назначение. Перед следующим устройством проверьте свежий контакт, версию APK, назначение и применённую ревизию. Для HMI дополнительно проверьте готовность, фактическую версию JavaScript и время подтверждения после установки.

### Наблюдение за планшетами

Сборщик использует Go 1.26. Он проверяет только указанные в `deploy/targets.json` частные IPv4. Добавляйте в этот список физические устройства любой системы после проверки адреса и ссылки MDMesh. Пустой ref отключает MDM для одной цели. Регистрация приложения автоматически включает метрики Tablet Core. Адрес из заявки не становится целью ping.

После зелёного main выполняйте `bash deploy/central.sh` для реестра и `bash deploy/monitor.sh` для сборщиков. Нужны crane, glab, gh, kubectl, Python 3 и Go. Для отката используйте предыдущий проверенный digest соответствующего Deployment и предыдущую версию политик. Дашборд устанавливается через `python3 deploy/dashboard.py | kubectl --context central -n scada-monitor apply -f -`. Проверьте настройки доставки в Grafana до установки группы через `python3 deploy/alerts.py --apply`. Команда заменяет только группу tablet-fleet, без тестовой рассылки.

* На node-1 и edge-2 отдельные pod без hostNetwork и NET_RAW отправляют по пять ICMP Echo с интервалом секунду. Внешний адрес определяется SNAT узла. Срок ожидания до конца серии составляет девять секунд. Prometheus сохраняет последнюю завершённую серию на момент опроса. Потерю ping проверяйте вместе с heartbeat и возрастом данных MDMesh.
* Сборщик на edge-2 читает MDMesh раз в минуту. Значения могут оставаться последними известными. Перезагрузки и смены точки считаются по соседним наблюдениям. При перезапуске сборщика счётчики начинают с нуля. BSSID, пользовательский ввод, адреса запросов и тексты исключений в Loki не передаются.
* Реестр пишет структурированные tablet.state и tablet.action в stdout. Для Android в центральный журнал попадает последнее событие каждого типа между опросами Prometheus. Счётчик учитывает также промежуточные события из доступного окна MDMesh. После рестарта возможен повтор. Это диагностика, не аудит решений.
* Расширенное сообщение включается заголовком X-Tablet-Telemetry. События в памяти клиента ограничены размером пакета. При обрыве после приёма возможен повтор, при завершении приложения до отправки возможна потеря. Старая версия APK передаёт базовое состояние, её флаг responsive не диагностирует зависание WebView. У SCADA pending — размер локального журнала ожидающих отправки решений, у ОК — выполняемые записи. Сбой процесса, остановивший heartbeat, обнаруживается по отсутствию связи.
