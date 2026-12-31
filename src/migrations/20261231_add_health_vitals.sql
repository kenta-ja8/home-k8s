BEGIN;

CREATE TABLE IF NOT EXISTS main.h_heart_rate_variabilities
    (LIKE main.h_heart_rates INCLUDING ALL);
CREATE TABLE IF NOT EXISTS main.h_resting_heart_rates
    (LIKE main.h_heart_rates INCLUDING ALL);
CREATE TABLE IF NOT EXISTS main.h_wrist_temperatures
    (LIKE main.h_heart_rates INCLUDING ALL);

COMMIT;
