# Healthcare Collector V2

Collector Main calls five metric-specific V2 shortcuts in the original order:
Active Energy, Sleep, Mindful Minutes, Heart Rate, Resting Energy. The
existing trigger, interval, network guard and V1 shortcuts are retained.

Each shortcut uses the original Find Health Samples filter (one-day lookback,
30 days for mindfulness), extracts parallel property lists and sends one
JSON POST to /v2/healthcare-collect. No per-sample loop is necessary.

## Regenerate a collector

Export the original five shortcuts locally, extract their workflow plists,
and place the Shortcut.wflow files in directories named activeEnergy, sleep,
mindfulMinute, heartRate and restingEnergy. Never commit these personal
exports or the configured server URL.

```sh
python3 -B build_health_v2_collectors.py /path/to/originals <collector-const-id> '/tmp/Heart Rate Collector V2.shortcut' --metric heartRate
shortcuts sign --mode people-who-know-me --input '/tmp/Heart Rate Collector V2.shortcut' --output '/tmp/Heart Rate Collector V2 signed.shortcut'
```

Repeat with the other metric names as needed. Import the signed shortcut.
The URL is derived from the existing Collector Const; only the legacy
path suffix is replaced. On iPhone, grant the required Health and server
permissions on first run. To roll back, change the corresponding Run
Shortcut in Collector Main back to the original V1 collector.

## API

The server validates column lengths, string types, dates and numeric values,
limits requests to 4 MiB and 10,000 samples, and writes up to 500 rows per
batch. V1 and V2 share a per-metric table lock and the legacy deduplication
key (start_time, value, source). No schema migration is required.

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

The five metrics passed a real-device manual submission on 2026-12-31.
For backend regression tests, run `go test ./...` from src. The PostgreSQL
integration tests require an isolated disposable database configured via
HEALTH_V2_TEST_DSN; never use the production database for these tests.

## Optional vital metrics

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
