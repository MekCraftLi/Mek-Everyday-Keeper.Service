CREATE TABLE IF NOT EXISTS energy_weather_samples (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    sampled_at          TEXT NOT NULL,
    ts                  INTEGER NOT NULL,
    source              TEXT NOT NULL,
    station_id          TEXT,
    station_name        TEXT,
    temp_c              REAL,
    feels_temp_c        REAL,
    humidity_pct        REAL,
    wind_speed_ms       REAL,
    wind_dir            TEXT,
    wind_power          TEXT,
    pressure_hpa        REAL,
    rain_1h_mm          REAL,
    weather_info        TEXT,
    sunrise             TEXT,
    sunset              TEXT,
    forecast_next_min_c REAL,
    forecast_next_max_c REAL,
    forecast_next_info  TEXT,
    ac_outdoor_temp_c   REAL,
    raw_json            TEXT
);

CREATE INDEX IF NOT EXISTS idx_energy_weather_ts ON energy_weather_samples(ts);

CREATE TABLE IF NOT EXISTS energy_thermal_feedback (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    created_at   TEXT NOT NULL,
    ts           INTEGER NOT NULL,
    kind         TEXT NOT NULL,
    indoor_temp  REAL,
    outdoor_temp REAL,
    target_temp  REAL,
    note         TEXT
);

CREATE INDEX IF NOT EXISTS idx_energy_thermal_feedback_ts ON energy_thermal_feedback(ts);
