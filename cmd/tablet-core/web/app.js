const el = (id) => document.getElementById(id);
const route = "./v1/admin/devices";
const sso = document.documentElement.dataset.auth === "forward_auth";
let key = "";
let editing = false;
let servers = {};
let generation = 0;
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
  const result = await fetch(route + path, {
    method,
    headers: {
      ...(sso ? {"X-Tablet-Request":"admin"} : {Authorization:"Bearer "+key}),
      "Content-Type": "application/json",
    },
    body: JSON.stringify(body),
  });
  if (sso && (result.status === 401 || result.status === 403)) {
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
  if (result.status === 409)
    throw new Error(method === "POST" ? "Состояние изменилось. Обновите реестр." : "Имя уже занято. Выберите другое.");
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
  if (method === "GET") return result.json();
}
function logout() {
  generation++;
  key = "";
  el("editor").close();
  el("registry").hidden = el("logout").hidden = true;
  el("login").hidden = false;
  el("devices").replaceChildren();
  el("token").focus();
}
function fields(selected = "") {
  const urls = servers[el("app").value] || [];
  el("destination").hidden = !urls.length && !selected;
  el("server").required = !!urls.length || !!selected;
  el("server").replaceChildren(...urls.map(url => new Option(url, url)));
  if (selected) {
    if (!urls.includes(selected)) el("server").add(new Option("Выберите доступный сервер", ""));
    el("server").value = urls.includes(selected) ? selected : "";
  }
  const scada = el("app").value === "scada";
  el("hmi").hidden = !scada;
  el("assignment").textContent = scada ? "Код машины" : "Рабочее место";
  el("place").placeholder = scada ? "cm7" : "OTC-1";
}
el("app").onchange = () => fields();
function edit(device) {
  editing = !!device;
  el("heading").textContent = editing
    ? "Настройки планшета"
    : "Подключение планшета";
  el("save").textContent = editing ? "Сохранить" : "Подключить";
  el("pair").hidden = editing;
  el("code").required = !editing;
  el("code").value = el("error").textContent = "";
  el("device").value = device?.device ?? "";
  el("device").readOnly = editing;
  el("place").value = device?.profile ?? "";
  el("app").value = device?.app || "fact";
  el("app").disabled = editing;
  const options = device?.options || {};
  el("target").value = options.target || "";
  el("interval").value = options.interval || 8;
  el("orientation").value = options.orientation || "landscape";
  el("awake").checked = !options.sleep;
  el("kiosk").checked = options.orientation ? options.kiosk : true;
  fields(options.server);
  el("remove").hidden = !editing;
  el("note").textContent = editing
    ? "При активной сессии новое назначение может примениться после выхода оператора."
    : "Код действует 5 минут. Для имени используйте строчные латинские буквы и цифры, например tablet-01.";
  el("editor").showModal();
  el(editing ? "place" : "code").focus();
}
const outcomes = {
  queued: "Команда в очереди", form: "Открыта форма", dirty: "Есть несохранённый ввод",
  sending: "Идёт отправка", unknown: "Состояние ввода неизвестно", loading: "Ждём готовности",
  error: "Ошибка обновления", done: "Обновление выполнено",
};
function versions(d) {
  const target = d.options.target;
  const label = d.app === "scada" ? "JS" : "Flutter";
  return [
    "APK " + (d.apk || "—"),
    label + " " + (d.build || "—"),
    target && "Ожидается " + target + (d.build && target !== d.build ? " · расхождение" : ""),
    d.online && (d.ready ? "Готов" : "Готовность не подтверждена"),
    d.confirmed && "Подтверждено " + new Date(d.confirmed).toLocaleString("ru-RU"),
    outcomes[d.outcome],
  ].filter(Boolean).join("\n");
}
function render(data) {
  if (!el("editor").open) {
    servers = data.servers || {scada: data.origins};
    fields();
  }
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
  if (app === "scada") Object.assign(options, {
    orientation: el("orientation").value,
    sleep: !el("awake").checked, kiosk: el("kiosk").checked,
  });
  const data = { app, options, profile: el("place").value };
  if (!editing) {
    data.code = el("code").value.replace(/\s/g, "");
    if (!/^[a-f0-9]{12}$/i.test(data.code)) {
      el("error").textContent = "Введите все 12 символов кода.";
      return;
    }
  }
  el("save").disabled = el("remove").disabled = true;
  try {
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
setInterval(() => {
  if (!el("registry").hidden) refresh();
}, 5000);
