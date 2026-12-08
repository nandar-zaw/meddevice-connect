import hmac
import logging
import os
import threading
import time
from concurrent import futures

import grpc

import device_pb2 as pb
import device_pb2_grpc as rpc
from firmware import Firmware


class FirmwareService(rpc.FirmwareServicer):
    def __init__(self, firmware, lock, token):
        self.firmware = firmware
        self.lock = lock
        self.token = token

    def Apply(self, request, context):
        metadata = dict(context.invocation_metadata())
        authorization = metadata.get("authorization", "").encode()
        if not hmac.compare_digest(authorization, self.token):
            context.abort(grpc.StatusCode.UNAUTHENTICATED, "invalid service credential")
        try:
            action = pb.Action.Name(request.action)
        except ValueError:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "unknown action")
        try:
            with self.lock:
                state = self.firmware.apply(action)
        except ValueError as error:
            context.abort(grpc.StatusCode.FAILED_PRECONDITION, str(error))
        return pb.CommandResult(state=pb.State.Value(state.value))


def main():
    logging.basicConfig(level=logging.INFO, format="%(levelname)s %(message)s")
    secret = os.environ["DEVICE_TOKEN"]
    token = f"Bearer {secret}"
    firmware = Firmware(fault_after=int(os.getenv("FAULT_AFTER_SAMPLES", "0")))
    lock = threading.Lock()
    server = grpc.server(futures.ThreadPoolExecutor(max_workers=4))
    rpc.add_FirmwareServicer_to_server(FirmwareService(firmware, lock, token.encode()), server)
    server.add_insecure_port(os.getenv("FIRMWARE_LISTEN", "0.0.0.0:50052"))
    server.start()
    with grpc.insecure_channel(os.getenv("TELEMETRY_TARGET", "backend:50051")) as channel:
        telemetry = rpc.TelemetryStub(channel)
        try:
            while True:
                with lock:
                    sample = firmware.sample()
                reading = pb.Reading(
                    device_id="bench-01",
                    temperature_c=sample.temperature_c,
                    vibration_mm_s=sample.vibration_mm_s,
                    motor_rpm=sample.motor_rpm,
                    state=pb.State.Value(sample.state.value),
                )
                try:
                    telemetry.Publish(reading, metadata=(("authorization", token),), timeout=2)
                except grpc.RpcError as error:
                    logging.warning("Telemetry delivery failed (%s)", error.code().name)
                time.sleep(1)
        finally:
            server.stop(0)


if __name__ == "__main__":
    main()
