# Healthcare Collector v2 (prototype)

The existing /healthcare-collect endpoint and the iPhone automations are unchanged.
Do not enable v2 production sending before the checks below.

## Why
- Existing Heart Rate Collector creates a dictionary for every sample in a Repeat Each.
- Server v1 SELECTs for each sample, then INSERTs each new sample. It also logs individual records.
- v2 moves row assembly to Go; one iPhone Find action feeds eight bulk detail
  actions. Server accepts one metric per POST, validates all columns, and saves
  in bounded batches of 500 using the legacy deduplication key
  (start_time, value, source). It skips logging individual samples.
- For 1,000 unique samples, v1 executes 1,000 SELECTs and up to 1,000 INSERTs;
  v2 executes 2 SELECTs, at most 2 multi-row INSERTs, plus a table lock and transaction.
  This is a query-count estimate, not a measured latency improvement.

## Stage 1: read-only iPhone probe
Generate with `python3 build_health_v2_probe.py /path/to/probe.xml`.
Sign with Apple Shortcuts CLI and import into the Mac Shortcuts library under
Heart Rate Collector V2 Probe. The probe reads at most three heart-rate samples
from today, checks counts for every detail, and displays counts only. It does not
send data, save data, or modify Health. Run on iPhone once; all nine counts should
equal three (or equal the actual sample count if fewer samples are available).
macOS cannot execute the Health actions.

## Stage 2: wire format and rollout
If counts match, independently verify each detail's sample order and format with
a small on-device preview; no actual values need to leave the phone. Format
startDate/endDate as RFC3339 and duration to the same format as v1. Confirm
native list values remain JSON arrays rather than newline-joined strings,
including blank fields, duplicate values, and empty sample sets.
Only then connect the sender to POST /v2/healthcare-collect.
Example synthetic payload:
```json
{
  "metric": "heartRate",
  "value": ["72", "73"],
  "startDate": ["2026-01-01T09:00:00+09:00", "2026-01-01T09:01:00+09:00"],
  "endDate": ["2026-01-01T09:00:01+09:00", "2026-01-01T09:01:01+09:00"],
  "type": ["Heart Rate", "Heart Rate"],
  "unit": ["count/min", "count/min"],
  "duration": ["00:00:01", "00:00:01"],
  "source": ["Test Watch", "Test Watch"],
  "name": ["Heart Rate", "Heart Rate"]
}
```
Metric values: heartRate, sleep, activeEnergy, restingEnergy, mindfulMinute.
No schema changes are included. For now, serialize concurrent v2 writes with
a table lock. Do not run overlapping v1/v2 collectors concurrently on the same
metric. Before deployment, verify PostgreSQL schema/types/indexes and test
non-production database insertion and retry; a unique index on the legacy key
may allow replacing the lock with ON CONFLICT DO NOTHING if existing data
and semantics permit it. Keep the original collector as rollback. Test the
same window and compare record counts, timestamp/value/source correspondence,
and elapsed time before changing the iPhone automation. If the Health action
itself is slow, reduce time windows and use a safe overlap; never silently
truncate samples. Consider native HealthKit anchored queries only if the
Shortcuts bulk extraction is not lossless or remains too slow.

## Stage 2a: on-device performance comparison

`python3 build_health_v2_benchmark.py /path/to/benchmark.shortcut 500`
creates a local-only performance probe; sign it and import it. The revised
import is named **Heart Rate Collector V2 Timing** on the iPhone.
It reads up to 500 samples once, times bulk creation/serialization, displays
the character count and lengths of the columns after JSON parsing, and then
times a representative old-style row loop over the exact same samples.
There is no network access, no health writes, and no actual data displayed.
The row-loop variant is not an export of the original collector; benchmark
results are provisional until its fields and formats are verified. If a
list is coerced into a single string, the post-serialization item count
will differ; adjust the array encoding before production deployment.

Measured 2026-12-31: 229 heart-rate samples, Find 0 s, V2 0 s and
representative V1 3 s (integer-second display). JSON text 27,339 vs 43,967
characters; all eight parsed columns contained 229 items. Actual transport
and PostgreSQL latency were not measured.

`build_health_v2_validation.py` generates the **Heart Rate Collector V2 Validate**
shortcut: reads up to 10 samples, verifies the serialized shape of every column
(including RFC3339 dates and legacy duration), compares each row with the
same sample's individually extracted properties. Only the format-pass counts
and matching row count are displayed. No health data is written or sent.

## Validated format and backend
2026-12-31 iPhone Validate Dates: all eight JSON array fields matched expected
format; start/end counts 10/10, row comparison 10/10. Format Date (two bulk
actions) uses RFC3339 with seconds and offset; no per-sample loop in the
production payload builder.
Generate a loop-free request body for any of the five metrics:
`python3 build_health_v2_payload.py heartRate /path/to/payload.shortcut`.
The caller should pass the existing Find Health Samples action's native list
to preserve its filter/window. The payload builder returns JSON text; the
caller sends it to /v2/healthcare-collect using the existing host/authorization.
The new sender is not connected to the existing automation until rollout.
Heart rate only has been validated on an actual iPhone; other metrics must
pass the same shape and correspondence check before switching.

Isolated PostgreSQL 17 (temporary Podman container), 1,001 synthetic rows:
V1 770 ms initial / 412 ms retry; V2 36 ms initial / 22 ms retry.
V2 retry inserted zero; changing one source inserted exactly one. These are
local synthetic measurements; actual Pi/network latency and production
schema/indexes remain to be checked before switching. Unit tests and vet pass.
The integration test is opt-in and uses connection-local temporary tables.

Production metadata checked 2026-12-31: PostgreSQL 18.0, heart rate roughly
138k rows / 33 MB, numeric value double precision, duration_seconds integer,
start/end timestamptz(6), no natural-key index. V2 canonicalizes numeric
values for dedup (sleep remains text), uses typed VALUES JOIN rather than
a large OR predicate, and shares the heart-rate table lock with the legacy
path while both versions may operate. V1 API remains available.
Isolation test on same PostgreSQL 18.0 and actual column types: 1,001
records inserted in ~29 ms; repeated and numeric-alias retries ~10 ms,
zero extra rows. Legacy ~546 ms initial / 284 ms retry. On a 138,002-row
synthetic table without a natural-key index the 1,001-item retry took 44 ms.
No production index/schema change needed for the initial rollout.

## Heart rate production rollout (2026-12-31)

Generate the two heart-rate shortcuts with the existing Collector Const
shortcut identifier on the target device (never put the host in this repository):

```sh
python3 -B build_heart_rate_v2_collector.py <collector-const-id> '/tmp/Heart Rate Collector V2 Manual Test.shortcut' --manual
python3 -B build_heart_rate_v2_collector.py <collector-const-id> '/tmp/Heart Rate Collector V2.shortcut'
```

Sign each using `shortcuts sign --mode people-who-know-me` and import with its
intended name. The sender finds today's heart-rate samples without a limit,
sends the column arrays once, and checks that only the route suffix is changed.
The manual variant displays only counts. The automatic variant does not show
a success dialog. Existing host configuration, collection window, trigger and
network guard remain unchanged. On initial iPhone use, verify the Health and
same-server permissions as requested by Shortcuts.

Production deployment: all three server replicas rolled out; empty V2 request
returned HTTP 200. The iPhone manual send returned HTTP 200 in 35 ms at the
server; no new rows were written because the samples had already been collected.
Collector Main now calls Heart Rate Collector V2 for heart rate only. The four
other collectors are unchanged, and the old Heart Rate Collector is retained.
If V2 encounters a problem, change just that Run Shortcut back to Heart Rate
Collector. Confirm a subsequent automatic V2 request before considering further
metrics.

## All-metric collector

Export the original five shortcuts locally as personal backups. Extract the
workflow plist using the signed archive's public signing key and macOS
`aea decrypt` / `aa extract`; do not commit or share the signed originals.
Place the `Shortcut.wflow` files under local directories named activeEnergy,
sleep, mindfulMinute, heartRate and restingEnergy. Generate the consolidated
collector with:

```sh
python3 -B build_health_v2_collectors.py /path/to/originals <collector-const-id> '/tmp/Healthcare Collector V2.shortcut' --manual
```

This preserves the exact legacy Find Health Samples predicates and their
order (the original heart-rate/energy/sleep filters use the 1-day lookback,
mindful uses 30 days). It obtains Collector Const once and issues five
column-oriented POSTs with the same host and V2 suffix. No per-sample loop,
no Health writes, no payload logging. Manual mode displays received and inserted counts for each metric.
The consolidated manual test passed for all five metrics on iPhone.
For production, retain the original modular arrangement so each metric
can be inspected and rerun independently, using the exact same generator:

```sh
python3 -B build_health_v2_collectors.py /path/to/originals <collector-const-id> '/tmp/Heart Rate Collector V2.shortcut' --metric heartRate
```

Repeat for activeEnergy, sleep, mindfulMinute and restingEnergy, signing
each as described above. Each production workflow contains one native
Find, one bulk POST, and no per-sample loop. Collector Main calls the five
metric-specific V2 shortcuts in the original order; its trigger, interval,
network guard, and other actions remain unchanged. Old V1 shortcuts remain
as rollback. V1 and V2 use the same per-metric lock during transition; no
schema migration. The consolidated manual and intermediate test shortcuts
were removed after validation; they can be regenerated from source.

Sleep and mindful-session legacy records use empty strings for both unit and
source. V2 omits those two category columns, and the server fills blanks to
preserve the existing row representation and deduplication key. Numeric
heart-rate and energy metrics continue to require both complete columns.

Mindful sessions also have no numeric quantity in the legacy collector (it
converted the empty Value to zero, keeping the session length in Duration).
The V2 input omits Value for that metric and the backend applies the same
legacy conversion. Received row count is determined by Start Date; the
numeric metrics and sleep still require a matching Value array.
