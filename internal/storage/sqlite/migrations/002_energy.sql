CREATE TABLE IF NOT EXISTS energy_meter_samples (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    sampled_at            TEXT NOT NULL,
    ts                    INTEGER NOT NULL,
    ok                    INTEGER NOT NULL DEFAULT 1,
    http_status           INTEGER,
    error_type            TEXT,
    error_message         TEXT,
    balance               REAL,
    power                 REAL,
    delta_seconds         INTEGER,
    balance_consumed      REAL,
    power_consumed        REAL,
    balance_rate_per_hour REAL,
    power_rate_per_hour   REAL,
    is_recharge           INTEGER NOT NULL DEFAULT 0,
    recharge_balance      REAL,
    recharge_power        REAL,
    source                TEXT NOT NULL DEFAULT 'timer',
    raw_json              TEXT
);

CREATE INDEX IF NOT EXISTS idx_energy_meter_ts ON energy_meter_samples(ts);
CREATE INDEX IF NOT EXISTS idx_energy_meter_ok_ts ON energy_meter_samples(ok, ts);

CREATE TABLE IF NOT EXISTS energy_alerts (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    created_at      TEXT NOT NULL,
    ts              INTEGER NOT NULL,
    alert_type      TEXT NOT NULL,
    severity        TEXT NOT NULL,
    title           TEXT NOT NULL,
    message         TEXT NOT NULL,
    metric_value    REAL,
    threshold_value REAL,
    delivered       INTEGER NOT NULL DEFAULT 0,
    delivery_detail TEXT,
    sample_id       INTEGER
);

CREATE INDEX IF NOT EXISTS idx_energy_alerts_ts ON energy_alerts(ts);
CREATE INDEX IF NOT EXISTS idx_energy_alerts_type_ts ON energy_alerts(alert_type, ts);

CREATE TABLE IF NOT EXISTS energy_ac_samples (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    sampled_at         TEXT NOT NULL,
    ts                 INTEGER NOT NULL,
    ok                 INTEGER NOT NULL DEFAULT 1,
    error_type         TEXT,
    error_message      TEXT,
    device_name        TEXT,
    ip_address         TEXT,
    power_on           INTEGER,
    mode               INTEGER,
    mode_name          TEXT,
    target_temp        REAL,
    indoor_temp        REAL,
    outdoor_temp       REAL,
    fan_speed          INTEGER,
    eco_mode           INTEGER,
    aux_heating        INTEGER,
    realtime_power_w   REAL,
    total_energy_kwh   REAL,
    delta_seconds      INTEGER,
    ac_energy_consumed REAL,
    ac_rate_per_hour   REAL,
    source             TEXT NOT NULL DEFAULT 'daemon',
    meter_sample_id    INTEGER,
    raw_json           TEXT
);

CREATE INDEX IF NOT EXISTS idx_energy_ac_ts ON energy_ac_samples(ts);
CREATE INDEX IF NOT EXISTS idx_energy_ac_ok_ts ON energy_ac_samples(ok, ts);
