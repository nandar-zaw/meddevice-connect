CREATE TABLE IF NOT EXISTS readings (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    device_id text NOT NULL CHECK (device_id = 'bench-01'),
    temperature_c double precision NOT NULL CHECK (temperature_c BETWEEN 0 AND 100),
    vibration_mm_s double precision NOT NULL CHECK (vibration_mm_s BETWEEN 0 AND 20),
    motor_rpm integer NOT NULL CHECK (motor_rpm BETWEEN 0 AND 3000),
    state text NOT NULL CHECK (state IN ('IDLE', 'RUNNING', 'STOPPED', 'FAULT')),
    CHECK ((state = 'RUNNING' AND motor_rpm > 0) OR (state <> 'RUNNING' AND motor_rpm = 0))
);

CREATE TABLE IF NOT EXISTS audit_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor text NOT NULL,
    action text NOT NULL,
    outcome text NOT NULL,
    operation_id text NOT NULL
);
