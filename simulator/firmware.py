"""Synthetic firmware state machine running in a normal Python process."""

import random
from dataclasses import dataclass
from enum import Enum


class State(Enum):
    IDLE = "IDLE"
    RUNNING = "RUNNING"
    STOPPED = "STOPPED"
    FAULT = "FAULT"


@dataclass(frozen=True)
class Sample:
    temperature_c: float
    vibration_mm_s: float
    motor_rpm: int
    state: State


class Firmware:
    transitions = {
        (State.IDLE, "START"): State.RUNNING,
        (State.STOPPED, "START"): State.RUNNING,
        (State.RUNNING, "STOP"): State.STOPPED,
        (State.IDLE, "RESET"): State.IDLE,
        (State.STOPPED, "RESET"): State.IDLE,
        (State.FAULT, "RESET"): State.IDLE,
    }

    def __init__(self, fault_after=0, rng=None):
        self.state = State.IDLE
        self.fault_after = fault_after
        self.running_samples = 0
        self.rng = rng if rng is not None else random.Random()

    def apply(self, action):
        next_state = self.transitions.get((self.state, action))
        if next_state is None:
            raise ValueError(f"{action} is unavailable in {self.state.value}")
        self.state = next_state
        self.running_samples = 0
        return self.state

    def sample(self):
        if self.state is State.RUNNING:
            self.running_samples += 1
            if self.fault_after and self.running_samples >= self.fault_after:
                self.state = State.FAULT
            else:
                return Sample(
                    round(self.rng.uniform(38, 49), 2),
                    round(self.rng.uniform(0.6, 1.8), 2),
                    self.rng.randint(1180, 1220),
                    self.state,
                )
        if self.state is State.FAULT:
            return Sample(85, 0, 0, self.state)
        return Sample(round(self.rng.uniform(22, 26), 2), 0, 0, self.state)
