const el = (id) => document.getElementById(id);
const route = "./v1/admin/devices";
const sso = document.documentElement.dataset.auth === "forward_auth";
let key = "";
let editing = false;
let selected = null;
let servers = {}, forms = {};
let generation = 0, watchUntil = 0;
const screens = {
  hmi: "Экран машины",
  loading: "Загрузка HMI",
  offline: "Нет связи с HMI",
  "invalid-machine": "Неизвестная машина",
  login: "Вход",
  settings: "Настройки",
  auth: "Авторизация",
  hub: "Рабочая сессия",
  startup: "Запуск",
};
async function request(path, method = "GET", body) {
  const result = await fetch(path.startsWith("forms/") || path.startsWith("requests/") ? "./v1/admin/" + path : route + path, {
    method,
    headers: {
      ...(sso ? {"X-Tablet-Request":"admin"} : {Authorization:"Bearer "+key}),
      "Content-Type": "application/json",
    },
    body: JSON.stringify(body),
  });
  if (sso && (result.status === 401 || result.status === 403)) {
    el("designer").close();
    el("devices").replaceChildren();
    el("registry").hidden = true;
    el("editor").close();
    el("login").hidden = false;
    if(result.status===401) location.replace("./");
    throw new Error("Доступ к реестру запрещён. Проверьте права и обновите страницу.");
  }
  if (result.status === 401) {
    logout();
    throw new Error("Ключ не принят. Проверьте его и повторите вход.");
  }
  if (path.startsWith("forms/") && !result.ok)
    throw new Error(result.status === 409 ? "Форма изменилась. Откройте её заново." : "Проверьте адреса, ключи полей и значения по умолчанию.");
  if (result.status === 409)
    throw new Error(method === "POST" ? "Состояние изменилось. Обновите реестр." : "Имя уже занято. Выберите другое.");
  if (result.status === 404 && (path.startsWith("requests/") || body?.request))
    throw new Error("Заявка закрыта или планшет потерял связь. Проверьте список заявок.");
  if (result.status === 404)
    throw new Error(
      editing
        ? "Устройство уже удалено."
        : "Код неверен или истёк. Проверьте код на планшете.",
    );
  if (!result.ok)
    throw new Error(
      "Не удалось выполнить запрос. Проверьте данные и подключение.",
    );
  if (result.status === 200) return result.json();
}
function logout() {
  el("designer").close();
  generation++;
  key = "";
  el("editor").close();
  el("registry").hidden = el("logout").hidden = true;
  el("login").hidden = false;
  el("devices").replaceChildren();
  el("token").focus();
}
function destinations(app) {
  return [...new Set([...(servers[app] || []), ...(forms[app]?.servers || [])])];
}
function fields(selected = "", values = {}) {
  const app = el("app").value;
  const urls = destinations(app);
  el("suggestions").replaceChildren(...urls.map(url => new Option(url, url)));
  el("server").value = selected || urls[0] || "";
  el("serverHelp").textContent = app === "fact" ?
    "HTTPS-адрес приложения с путём /fact. Вход через Authelia на этом же сервере." :
    "Укажите адрес с портом без пути. Для локального IP допустим HTTP.";
  el("extras").replaceChildren();
  for (const f of forms[app]?.fields || []) {
    const label = document.createElement("label");
    label.textContent = f.label;
    const input = document.createElement(f.type === "select" ? "select" : "input");
    input.dataset.key = f.key;
    const value = values[f.key] ?? f.default;
    if (f.type === "select") input.replaceChildren(new Option("Выберите значение", ""), ...f.choices.map(x => new Option(x,x)));
    else input.type = f.type === "boolean" ? "checkbox" : f.type;
    if (f.type === "number") input.step = "any";
    if (f.type === "boolean") input.checked = value === true;
    else {
      input.value = value ?? "";
      input.required = f.required;
    }
    label.append(input);
    el("extras").append(label);
  }
  const scada = el("app").value === "scada";
  el("hmi").hidden = !scada;
  el("assignment").textContent = scada ? "Код машины" : "Рабочее место";
  el("place").placeholder = scada ? "cm7" : "OTC-1";
}
el("app").onchange = () => fields();
function edit(device, entry = null) {
  selected = entry;
  el("review").hidden = !entry;
  el("review").textContent = entry ? identity(entry) + " · " + (entry.info.localIp || entry.peer) + " · № " + entry.id.slice(0,8) : "";
  editing = !!device;
  el("heading").textContent = editing
    ? "Настройки планшета"
    : "Подключение планшета";
  el("save").textContent = editing ? "Сохранить" : "Подключить";
  el("pair").hidden = editing || !!entry;
  el("code").required = !editing && !entry;
  el("code").value = el("error").textContent = "";
  el("device").value = device?.device ?? "";
  el("device").readOnly = editing;
  el("place").value = device?.profile ?? "";
  el("app").value = device?.app || entry?.app || "fact";
  el("app").disabled = editing || !!entry;
  const options = device?.options || {};
  el("target").value = options.target || "";
  el("interval").value = options.interval || 8;
  el("orientation").value = options.orientation || "landscape";
  el("awake").checked = !options.sleep;
  el("kiosk").checked = options.orientation ? options.kiosk : true;
  fields(options.server, options.values);
  el("remove").hidden = !editing;
  el("note").textContent = entry ? "Убедитесь, что заявка пришла с нужного планшета. После подключения он получит доступ к назначенному экрану." : editing
    ? "При активной сессии новое назначение может примениться после выхода оператора."
    : "Код действует 5 минут. Для имени используйте строчные латинские буквы и цифры, например tablet-01.";
  el("editor").showModal();
  el(editing ? "place" : entry ? "device" : "code").focus();
}
const outcomes = {
  queued: "Команда в очереди", form: "Открыта форма", dirty: "Есть несохранённый ввод",
  sending: "Идёт отправка", unknown: "Состояние ввода неизвестно", loading: "Ждём готовности",
  error: "Ошибка обновления", done: "Обновление выполнено",
};
function recoveryDetails(journal) {
  if (!journal) return "";
  const [pending, review, kind, cause, attempts, status, created] = journal.split("/");
  const reasons = {legacy:"старый формат", conflict:"конфликт версий", refused:"отказ сервера",
    network:"ошибка сети", retry:"повторная отправка", unconfirmed:"нет подтверждения"};
  const action = kind === "retag" ? "разметка" : "ответ на запрос";
  return `До обработки в очереди ${pending}, на проверке ${review}. Старейшая запись • ${action}, ${new Date(+created).toLocaleString("ru-RU")}, ${reasons[cause]}${+status ? " HTTP " + status : ""}. Повторов с ошибкой • ${attempts}`;
}
function versions(d) {
  const target = d.options.target;
  const label = d.app === "scada" ? "JS" : "Flutter";
  return [
    "APK " + (d.apk || "—"),
    label + " " + (d.build || "—"),
    target && "Ожидается " + target + (d.build && target !== d.build ? " · расхождение" : ""),
    d.online && (d.ready ? "Готов" : "Готовность не подтверждена"),
    d.confirmed && "Подтверждено " + new Date(d.confirmed).toLocaleString("ru-RU"),
    d.outcome && !d.online ? "Последний статус • " + outcomes[d.outcome] : outcomes[d.outcome],
    d.pendingWrites !== undefined && "Сейчас в очереди • " + d.pendingWrites,
    d.outcome === "sending" && d.app === "scada" && d.online && d.pendingWrites === undefined && "Нет данных о размере очереди",
    recoveryDetails(d.journal),
  ].filter(Boolean).join("\n");
}
function identity({info}) {
  return [info.brand, info.model].filter(Boolean).join(" ") || "Модель неизвестна";
}
function renderRequests(entries) {
  const list = el("requests");
  el("inbox").hidden = !entries.length;
  const focused = list.contains(document.activeElement) ? document.activeElement.id : "";
  const rows = entries.map(entry => {
    const {id, info, peer, app} = entry;
    const row = document.createElement("article");
    const time = value => new Date(value).toLocaleTimeString("ru-RU");
    function column(title, ...lines) {
      const box = document.createElement("div");
      const heading = document.createElement("strong");
      heading.textContent = title;
      box.append(heading);
      for (const line of lines.filter(Boolean)) {
        const text = document.createElement("span");
        text.textContent = line;
        box.append(text);
      }
      row.append(box);
    }
    column(identity(entry), app === "scada" ? "SCADA" : "Оперативный контроль",
      [info.android && "Android " + info.android, info.apk && "APK " + info.apk,
       info.width && info.height && info.width + " × " + info.height].filter(Boolean).join(" · "));
    column(info.localIp || "Локальный IP неизвестен", "IP соединения · " + (peer || "—"),
      "Заявка № " + id.slice(0,8));
    column("Получена в " + time(entry.created),
      entry.last ? "Связь в " + time(entry.last) : "Ждём ответа планшета", "Действует до " + time(entry.expires));
    const buttons = document.createElement("div");
    const approve = document.createElement("button");
    approve.id = "approve-" + id;
    approve.textContent = "Назначить";
    approve.disabled = !entry.active;
    approve.onclick = () => edit(null, entry);
    const reject = document.createElement("button");
    reject.id = "reject-" + id;
    reject.textContent = "Отклонить";
    reject.onclick = async () => {
      if (!confirm("Отклонить заявку № " + id.slice(0,8) + " от " + identity(entry) + "? Для повторной заявки потребуется действие на планшете.")) return;
      try {
        await request("requests/" + id, "DELETE");
        await refresh();
      } catch (error) { alert(message(error)); }
    };
    buttons.append(approve, reject);
    row.append(buttons);
    return row;
  });
  list.replaceChildren(...rows);
  if (focused) el(focused)?.focus({preventScroll:true});
}
function render(data) {
  if (!el("editor").open && !el("designer").open) {
    forms = data.forms || {};
    servers = data.servers || {scada: data.origins};
    fields();
  }
  renderRequests(data.requests || []);
  el("counts").textContent =
    "В сети " +
    data.devices.filter((d) => d.online).length +
    " из " +
    data.devices.length +
    "   ·   Ожидают подключения " +
    data.pending;
  el("empty").hidden = !!data.devices.length;
  const focused = document.activeElement?.dataset.device;
  el("devices").replaceChildren();
  for (const d of data.devices) {
    const row = el("devices").insertRow();
    const values = [
      d.device,
      (d.app === "scada" ? "SCADA" : "ОК") + " · " + d.profile +
        (d.applied === d.revision ? " ✓ v" : " · ожидает v") + d.revision,
      d.online ? "В сети" : "Нет связи",
      d.online ? (screens[d.screen] ?? d.screen) : "—",
      versions(d),
      d.last ? new Date(d.last).toLocaleString("ru-RU") : "Ещё не было",
    ];
    values.forEach((value, i) => {
      const cell = row.insertCell();
      cell.dataset.label = document.querySelectorAll("th")[i].textContent;
      cell.textContent = value;
      if (i === 2 && d.online) cell.className = "online";
    });
    const button = document.createElement("button");
    button.textContent = "Настроить";
    button.dataset.device = d.device;
    button.onclick = () => edit(d);
    const actions = row.insertCell();
    if (d.options.server) {
      const host = document.createElement("small");
      host.textContent = d.options.server;
      row.cells[1].append(document.createElement("br"), host);
    }
    actions.append(button);
    const reload = document.createElement("button");
    reload.textContent = d.app === "scada" ? "Обновить страницу" : "Обновить экран";
    reload.disabled = !d.apk || d.applied !== d.revision || !["", "done", "error"].includes(d.outcome);
    reload.dataset.device = d.device + "/reload";
    reload.onclick = async () => {
      reload.disabled = true;
      try {
        await request("/" + encodeURIComponent(d.device) + "/reload", "POST",
          {cursor: d.cursor, revision: d.revision});
        watchUntil = Date.now() + 30000;
        await refresh();
      } catch (error) {
        el("sync").className = "fail";
        el("sync").textContent = message(error);
      }
    };
    actions.append(reload);
    if (focused === reload.dataset.device) reload.focus({preventScroll:true});
    if (focused === d.device) button.focus({ preventScroll: true });
  }
}
function message(error) {
  return error instanceof TypeError
    ? "Нет связи с сервером. Повторите попытку."
    : error.message;
}
async function refresh() {
  if (!sso && !key) return;
  const current = ++generation;
  try {
    const data = await request("");
    if (current !== generation) return;
    render(data);
    el("login").hidden = true;
    el("registry").hidden = el("logout").hidden = false;
    el("authError").textContent = "";
    el("sync").className = "";
    el("sync").textContent =
      "Обновлено в " + new Date().toLocaleTimeString("ru-RU");
  } catch (error) {
    const target = el(el("login").hidden ? "sync" : "authError");
    target.className = "fail";
    target.textContent = message(error);
  }
}
el("login").onsubmit = (e) => {
  e.preventDefault();
  key = el("token").value.trim();
  el("token").value = "";
  refresh();
};
el("logout").onclick = sso ? () => location.assign("/auth/logout") : logout;
if (sso) refresh();
el("add").onclick = () => edit();
el("cancel").onclick = () => el("editor").close();
async function change(remove) {
  const id = el("device").value;
  if (
    remove &&
    !confirm(
      "Отозвать доступ у " + id + "? Для возврата потребуется новый код.",
    )
  )
    return;
  const app = el("app").value;
  const options = {server: el("server").value, target: el("target").value.trim(), interval: Number(el("interval").value)};
  options.server = options.server.trim().replace(/\/$/, "");
  if (app === "fact" && /^https:\/\/[^/]+$/.test(options.server)) options.server += "/fact";
  options.values = {};
  for (const input of el("extras").querySelectorAll("[data-key]")) {
    if (input.type === "checkbox") options.values[input.dataset.key] = input.checked;
    else if (input.value !== "") options.values[input.dataset.key] = input.type === "number" ? input.valueAsNumber : input.value;
  }
  if (app === "scada") Object.assign(options, {
    orientation: el("orientation").value,
    sleep: !el("awake").checked, kiosk: el("kiosk").checked,
  });
  const data = { app, options, profile: el("place").value };
  if (selected) data.request = selected.id;
  else if (!editing && !remove) {
    data.code = el("code").value.replace(/\s/g, "");
    if (!/^[a-f0-9]{12}$/i.test(data.code)) {
      el("error").textContent = "Введите все 12 символов кода.";
      return;
    }
  }
  el("save").disabled = el("remove").disabled = true;
  try {
    if (!remove && !destinations(app).includes(options.server)) {
      if (!confirm("Добавить доверенный сервер " + options.server + " для этого приложения? На него будут отправляться данные операторов.")) return;
      const f = forms[app];
      forms[app] = await request("forms/" + app, "PUT", {...f, servers: [...(f.servers || []), options.server]});
    }
    await request(
      "/" + encodeURIComponent(id),
      remove ? "DELETE" : "PUT",
      remove ? undefined : data,
    );
    el("editor").close();
    await refresh();
  } catch (error) {
    el(el("editor").open ? "error" : "authError").textContent = message(error);
  } finally {
    el("save").disabled = el("remove").disabled = false;
  }
}
el("assign").onsubmit = (e) => {
  e.preventDefault();
  change(false);
};
el("remove").onclick = () => change(true);
let nextPoll = 0, polling = false;
setInterval(async () => {
  if (polling || el("registry").hidden || (Date.now() >= watchUntil && Date.now() < nextPoll)) return;
  polling = true;
  try { await refresh(); }
  finally { polling = false; nextPoll = Date.now() + 5000; }
}, 1000);

function appendField(f = {}) {
  const row = el("fieldTemplate").content.firstElementChild.cloneNode(true);
  const kind = row.querySelector(".kind");
  const initial = row.querySelector(".initial");
  row.querySelector(".caption").value = f.label || "";
  row.querySelector(".key").value = f.key || "";
  row.querySelector(".required").checked = f.required;
  row.querySelector(".choices input").value = (f.choices || []).join(", ");
  row.querySelector("button").onclick = () => row.remove();
  kind.onchange = () => {
    row.querySelector(".choices").hidden = kind.value !== "select";
    initial.type = kind.value === "boolean" ? "checkbox" : kind.value === "number" ? "number" : "text";
    initial.step = "any";
    initial.value = "";
  };
  kind.value = f.type || "text";
  kind.onchange();
  if (kind.value === "boolean") initial.checked = f.default === true;
  else initial.value = f.default ?? "";
  el("fieldList").append(row);
}
function loadForm() {
  const app = el("schemaApp").value;
  const f = forms[app];
  el("schemaError").textContent = "";
  el("destinations").value = (f.servers || []).join("\n");
  el("baseServers").textContent = servers[app]?.length ? "Серверы развёртывания · " + servers[app].join(", ") : "";
  el("fieldList").replaceChildren();
  (f.fields || []).forEach(appendField);
}
el("configure").onclick = () => { loadForm(); el("designer").showModal(); };
el("schemaApp").onchange = loadForm;
el("cancelSchema").onclick = () => el("designer").close();
el("addField").onclick = () => { appendField(); el("fieldList").lastElementChild.querySelector("input").focus(); };
el("definition").onsubmit = async event => {
  event.preventDefault();
  const app = el("schemaApp").value;
  const fields = [...el("fieldList").children].map(row => {
    const type = row.querySelector(".kind").value;
    const f = {type, key: row.querySelector(".key").value, label: row.querySelector(".caption").value.trim(),
      required: row.querySelector(".required").checked};
    const initial = row.querySelector(".initial");
    if (type === "boolean") f.default = initial.checked;
    else if (initial.value !== "") f.default = type === "number" ? initial.valueAsNumber : initial.value;
    if (type === "select") f.choices = row.querySelector(".choices input").value.split(",").map(x => x.trim());
    return f;
  });
  const urls = el("destinations").value.split("\n").map(x => x.trim()).filter(Boolean);
  el("saveSchema").disabled = true;
  try {
    forms[app] = await request("forms/" + app, "PUT", {revision: forms[app].revision, servers: urls, fields});
    el("designer").close();
    await refresh();
  } catch (e) {
    el("schemaError").textContent = message(e);
  } finally {
    el("saveSchema").disabled = false;
  }
};
