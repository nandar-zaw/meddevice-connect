import random
import unittest

from firmware import Firmware, State


class ManufacturingValidation(unittest.TestCase):
    def test_start_and_stop_cycle(self):
        device = Firmware(rng=random.Random(42))
        self.assertEqual(device.sample().motor_rpm, 0)
        self.assertEqual(device.apply("START"), State.RUNNING)
        for _ in range(100):
            reading = device.sample()
            self.assertEqual(reading.state, State.RUNNING)
            self.assertTrue(38 <= reading.temperature_c <= 49)
            self.assertTrue(0.6 <= reading.vibration_mm_s <= 1.8)
            self.assertTrue(1180 <= reading.motor_rpm <= 1220)
        self.assertEqual(device.apply("STOP"), State.STOPPED)
        self.assertEqual(device.sample().motor_rpm, 0)
        self.assertEqual(device.apply("RESET"), State.IDLE)

    def test_fault_latches_and_stops_motor_until_reset(self):
        device = Firmware(fault_after=2)
        device.apply("START")
        self.assertEqual(device.sample().state, State.RUNNING)
        fault = device.sample()
        self.assertEqual((fault.state, fault.temperature_c, fault.motor_rpm), (State.FAULT, 85, 0))
        with self.assertRaises(ValueError):
            device.apply("START")
        self.assertEqual(device.sample().state, State.FAULT)
        self.assertEqual(device.apply("RESET"), State.IDLE)
        self.assertEqual(device.apply("START"), State.RUNNING)
        self.assertEqual(device.sample().state, State.RUNNING)

    def test_rejected_commands_preserve_state(self):
        device = Firmware()
        with self.assertRaises(ValueError):
            device.apply("STOP")
        self.assertEqual(device.state, State.IDLE)
        device.apply("START")
        for action in ("START", "RESET", "UNKNOWN"):
            with self.assertRaises(ValueError):
                device.apply(action)
            self.assertEqual(device.state, State.RUNNING)
