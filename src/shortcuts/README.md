# Healthcare Collector V2

Collector Main calls eight metric-specific V2 shortcuts:
Active Energy, Sleep, Mindful Minutes, Heart Rate, Resting Energy, Heart Rate
Variability, Resting Heart Rate and Wrist Temperature. The existing trigger,
interval and network guard are unchanged.

Each shortcut uses the original Find Health Samples filter (one-day lookback,
30 days for mindfulness), extracts parallel property lists and sends one
JSON POST to /v2/healthcare-collect. No per-sample loop is necessary.

## Regenerate a collector

Export the current five original-metric V2 shortcuts locally (or use archived
exports of the original collectors), extract their workflow plists,
and place the Shortcut.wflow files in directories named activeEnergy, sleep,
mindfulMinute, heartRate and restingEnergy. Never commit these personal
exports or the configured server URL.

```sh
python3 -B build_health_v2_collectors.py /path/to/originals <collector-const-id> '/tmp/Heart Rate Collector V2.shortcut' --metric heartRate
shortcuts sign --mode people-who-know-me --input '/tmp/Heart Rate Collector V2.shortcut' --output '/tmp/Heart Rate Collector V2 signed.shortcut'
```

Repeat with the other metric names as needed. Import the signed shortcut.
The URL is derived from the existing Collector Const; the base URL still ends
in the original path and each V2 shortcut replaces that suffix. On iPhone,
grant the required Health and server permissions on first run. Do not delete
Collector Const or change its path without updating the V2 shortcuts.

## API

The server validates column lengths, string types, dates and numeric values,
limits requests to 4 MiB and 10,000 samples, and writes up to 500 rows per
batch. Concurrent requests share a per-metric table lock and use the unchanged
deduplication key (start_time, value, source). The retired V1 endpoint is no
longer served; historical rows remain unchanged.

Example using synthetic data:

```json
{
  "metric": "heartRate",
  "value": ["72"],
  "startDate": ["2026-01-01T09:00:00+09:00"],
  "endDate": ["2026-01-01T09:00:01+09:00"],
  "type": ["Heart Rate"],
  "unit": ["count/min"],
  "duration": ["00:00:01"],
  "source": ["Test Watch"],
  "name": ["Heart Rate"]
}
```

Sleep and mindful-session requests omit unit and source to preserve the
legacy empty strings. Mindful sessions also omit value (legacy zero);
duration carries their length. The V2 server logs only metric and counts.

All eight metrics passed real-device submissions on 2026-12-31 and 2027-01-01.
For backend regression tests, run `go test ./...` from src. The PostgreSQL
integration tests require an isolated disposable database configured via
HEALTH_V2_TEST_DSN; never use the production database for these tests.

## Additional vital metrics

The same generator can create three additional numeric collectors from the
existing Heart Rate Find action. Use `--metric heartRateVariability`,
`--metric restingHeartRate`, or `--metric wristTemperature`. The new
collectors look back 30 days to establish a baseline. They use separate
tables and the same bounded bulk endpoint. Apply
`src/migrations/20261231_add_health_vitals.sql` before deploying the new server.

Each new metric must report the corresponding Health sample type. Test the
collectors independently on the iPhone before adding them to Collector Main;
the wrist-temperature picker and permission must be confirmed on that device.
Wrist temperature represents the sleeping wrist measurement, not core body
temperature; do not substitute Body Temperature if the type is unavailable.
