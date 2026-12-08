"""Run once against a fresh Compose stack with FAULT_AFTER_SAMPLES=8."""
import json
import os
import time
from http.cookiejar import CookieJar
from http.client import HTTPConnection
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import HTTPCookieProcessor, Request, build_opener

from websockets.sync.client import connect
from websockets.exceptions import InvalidStatus

ORIGIN = os.getenv("MEDDEVICE_ORIGIN", "http://localhost:8080")


class Client:
    def __init__(self):
        self.cookies = CookieJar()
        self.http = build_opener(HTTPCookieProcessor(self.cookies))

    def call(self, path, expected=200, body=None):
        data = None if body is None else json.dumps(body).encode()
        request = Request(ORIGIN + path, data=data, headers={"Content-Type": "application/json"})
        try:
            with self.http.open(request, timeout=5) as response:
                status, content = response.status, response.read()
        except HTTPError as error:
            status, content = error.code, error.read()
        assert status == expected, (path, status, content)
        return json.loads(content) if content else None

    def login(self, role):
        self.call("/api/login", body={
            "username": role, "password": os.environ[role.upper() + "_PASSWORD"],
        })

    def stream(self, origin=ORIGIN):
        cookie = "; ".join(f"{item.name}={item.value}" for item in self.cookies)
        return connect(ORIGIN.replace("http://", "ws://", 1) + "/ws", origin=origin,
                       additional_headers={"Cookie": cookie} if cookie else None,
                       open_timeout=5, proxy=None)


def wait_state(stream, state):
    deadline = time.monotonic() + 15
    while (remaining := deadline - time.monotonic()) > 0:
        reading = json.loads(stream.recv(timeout=remaining))
        if reading["state"] == state:
            assert reading["device_id"] == "bench-01"
            return reading
    raise AssertionError(f"missing state {state}")


def expect_upgrade_denied(client, status, **kwargs):
    try:
        with client.stream(**kwargs):
            raise AssertionError("WebSocket upgrade should have been denied")
    except InvalidStatus as error:
        assert error.response.status_code == status


def main():
    # Readiness is separate from device availability, which is proven by live samples below.
    host = urlsplit(ORIGIN)
    conn = HTTPConnection(host.hostname, host.port, timeout=5)
    conn.request("GET", "/healthz")
    assert conn.getresponse().status == 200
    conn.close()

    viewer = Client()
    viewer.call("/api/readings", 401)
    expect_upgrade_denied(viewer, 401)
    viewer.call("/api/login", 401, {"username": "viewer", "password": "wrong"})
    viewer.login("viewer")
    expect_upgrade_denied(viewer, 403, origin="http://invalid.example")
    viewer.call("/api/commands", 403, {"action": "START"})

    operator = Client()
    operator.login("operator")
    operator.call("/api/commands", 400, {"action": "INVALID"})
    with viewer.stream() as stream:
        assert wait_state(stream, "IDLE")["motor_rpm"] == 0
        assert operator.call("/api/commands", body={"action": "START"})["state"] == "RUNNING"
        running = wait_state(stream, "RUNNING")
        assert 1180 <= running["motor_rpm"] <= 1220
        assert 38 <= running["temperature_c"] <= 49
        assert 0.6 <= running["vibration_mm_s"] <= 1.8
        assert any(item["id"] == running["id"] for item in viewer.call("/api/readings"))
        assert operator.call("/api/commands", body={"action": "STOP"})["state"] == "STOPPED"
        assert wait_state(stream, "STOPPED")["motor_rpm"] == 0
        assert operator.call("/api/commands", body={"action": "START"})["state"] == "RUNNING"
        fault = wait_state(stream, "FAULT")
        assert fault["motor_rpm"] == 0 and fault["temperature_c"] == 85
        operator.call("/api/commands", 409, {"action": "START"})
        assert operator.call("/api/commands", body={"action": "RESET"})["state"] == "IDLE"
        assert wait_state(stream, "IDLE")["motor_rpm"] == 0
    operator.call("/api/logout", 204, {})
    operator.call("/api/session", 401)
    print("Verified roles, validation, WebSocket origin, telemetry persistence and firmware transitions.")


if __name__ == "__main__":
    main()
