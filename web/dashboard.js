"use strict";

const byId = (id) => document.getElementById(id);
const login = byId("login");
const notice = byId("notice");
const controls = byId("controls");
const readings = new Map();
let socket;
let generation = 0;
let retry;
let commandPending = false;

async function api(path, method = "GET", body) {
  const options = { method };
  if (body !== undefined) {
    options.headers = { "Content-Type": "application/json" };
    options.body = JSON.stringify(body);
  }
  const response = await fetch(path, options);
  if (response.status === 204) return;
  const payload = await response.json();
  if (!response.ok) throw Object.assign(new Error(payload.error), { status: response.status });
  return payload;
}

function render(samples) {
  for (const sample of samples) readings.set(sample.id, sample);
  const recent = [...readings.values()].sort((a, b) => b.id - a.id);
  for (const older of recent.splice(30)) readings.delete(older.id);
  const latest = recent[0];
  for (const [id, value] of Object.entries({
    temperature: latest && `${latest.temperature_c} °C`,
    vibration: latest && `${latest.vibration_mm_s} mm/s`,
    motor: latest && `${latest.motor_rpm} rpm`,
    state: latest?.state
  })) byId(id).textContent = value ?? "—";
  byId("readings").replaceChildren(...recent.map((sample) => {
    const row = document.createElement("tr");
    for (const value of [new Date(sample.received_at).toLocaleTimeString(),
      sample.temperature_c, sample.vibration_mm_s, sample.motor_rpm, sample.state]) {
      row.insertCell().textContent = value;
    }
    return row;
  }));
}

function signedOut(message = "") {
  generation++;
  clearTimeout(retry);
  socket?.close();
  readings.clear();
  render([]);
  login.hidden = false;
  byId("bench").hidden = true;
  byId("logout").hidden = true;
  notice.textContent = message;
}

function connect(epoch) {
  const connection = byId("connection");
  connection.textContent = "Connecting";
  const current = new WebSocket(`ws://${location.host}/ws`);
  socket = current;
  current.addEventListener("open", async () => {
    if (epoch !== generation) return;
    connection.textContent = "Live stream connected";
    try {
      const history = await api("/api/readings");
      if (epoch === generation) render(history);
    } catch (error) {
      if (epoch !== generation) return;
      if (error.status === 401) signedOut("Session expired. Sign in again.");
      else notice.textContent = "Recent history is temporarily unavailable.";
    }
  });
  current.addEventListener("message", ({ data }) => {
    if (epoch === generation) render([JSON.parse(data)]);
  });
  current.addEventListener("close", async () => {
    if (epoch !== generation) return;
    connection.textContent = "Disconnected · readings may be stale";
    try {
      await api("/api/session");
    } catch (error) {
      if (epoch !== generation) return;
      if (error.status === 401) {
        signedOut("Session expired. Sign in again.");
        return;
      }
    }
    if (epoch === generation) retry = setTimeout(() => connect(epoch), 2000);
  });
}

function signedIn(role) {
  const epoch = ++generation;
  clearTimeout(retry);
  socket?.close();
  login.hidden = true;
  byId("bench").hidden = false;
  byId("logout").hidden = false;
  controls.hidden = role !== "operator";
  notice.textContent = "";
  connect(epoch);
}

login.addEventListener("submit", async (event) => {
  event.preventDefault();
  const button = login.querySelector("button");
  button.disabled = true;
  try {
    const { role } = await api("/api/login", "POST", Object.fromEntries(new FormData(login)));
    signedIn(role);
  } catch (error) {
    notice.textContent = error.message;
  } finally {
    login.elements.password.value = "";
    button.disabled = false;
  }
});

byId("logout").addEventListener("click", async () => {
  try {
    await api("/api/logout", "POST");
    signedOut();
  } catch (error) {
    notice.textContent = error.message;
  }
});

controls.addEventListener("click", async (event) => {
  const action = event.target.dataset.action;
  if (!action || commandPending) return;
  commandPending = true;
  const epoch = generation;
  const buttons = controls.querySelectorAll("button");
  for (const button of buttons) button.disabled = true;
  try {
    const result = await api("/api/commands", "POST", { action });
    if (epoch === generation) notice.textContent = `${action} applied · firmware reported ${result.state}`;
  } catch (error) {
    if (epoch !== generation) return;
    if (error.status === 401) signedOut("Session expired. Sign in again.");
    else notice.textContent = error.message;
  } finally {
    commandPending = false;
    for (const button of buttons) button.disabled = false;
  }
});

api("/api/session").then(({ role }) => {
  if (generation === 0) signedIn(role);
}).catch(() => {});
