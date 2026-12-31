package usecase

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func healthColumnsFixture() HealthColumns {
	return HealthColumns{
		Metric: "heartRate", Value: []string{"72", "73"},
		StartDate: []string{"2026-01-01T09:00:00+09:00", "2026-01-01T09:01:00+09:00"},
		EndDate:   []string{"2026-01-01T09:00:01+09:00", "2026-01-01T09:01:01+09:00"},
		Type:      []string{"Heart Rate", "Heart Rate"}, Unit: []string{"count/min", "count/min"},
		Duration: []string{"00:00:01", "00:00:01"}, Source: []string{"Test Watch", "Test Watch"},
		Name: []string{"Heart Rate", "Heart Rate"},
	}
}

func TestHealthColumnsPreserveRows(t *testing.T) {
	b := healthColumnsFixture()
	table, records, err := b.records()
	if err != nil || table != "h_heart_rates" || len(records) != 2 {
		t.Fatalf("unexpected result: %s, %d, %v", table, len(records), err)
	}
	for i, rec := range records {
		want, err := buildHealthRecord(Item{
			Value: b.Value[i], StartTime: b.StartDate[i], EndTime: b.EndDate[i],
			Type: b.Type[i], Unit: b.Unit[i], Duration: b.Duration[i],
			Source: b.Source[i], Name: b.Name[i],
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		want.BaseModel = rec.BaseModel
		if *want != rec {
			t.Fatalf("row %d differs from legacy conversion", i)
		}
	}
}

func TestHealthColumnsValidation(t *testing.T) {
	cases := map[string]func(*HealthColumns){
		"mismatched lengths": func(b *HealthColumns) { b.Source = []string{"one"} },
		"missing column":     func(b *HealthColumns) { b.Name = nil },
		"unknown metric":     func(b *HealthColumns) { b.Metric = "unknown" },
		"SQL in metric":      func(b *HealthColumns) { b.Metric = "heartRate; DROP TABLE h_heart_rates" },
		"malformed date":     func(b *HealthColumns) { b.StartDate[0] = "invalid" },
		"reversed dates":     func(b *HealthColumns) { b.EndDate[0] = "2025-12-31T00:00:00Z" },
		"invalid duration":   func(b *HealthColumns) { b.Duration[0] = "invalid" },
		"too many records":   func(b *HealthColumns) { b.Value = make([]string, maxHealthSamples+1) },
	}
	for name, modify := range cases {
		t.Run(name, func(t *testing.T) {
			b := healthColumnsFixture()
			modify(&b)
			if _, _, err := b.records(); err == nil {
				t.Fatal("expected validation failure")
			}
		})
	}
}

func TestHealthColumnsMetrics(t *testing.T) {
	for metric, want := range map[string]string{
		"sleep": "h_sleep_records", "activeEnergy": "h_active_energies",
		"restingEnergy": "h_resting_energies", "mindfulMinute": "h_mindful_minutes",
	} {
		b := healthColumnsFixture()
		b.Metric = metric
		table, records, err := b.records()
		if err != nil || table != want {
			t.Fatalf("%s: got %s %v", metric, table, err)
		}
		if metric == "mindfulMinute" && records[0].Value != "72" {
			t.Fatal("mindful minute conversion differs from v1")
		}
	}
}

func TestUniqueHealthRecords(t *testing.T) {
	_, records, err := healthColumnsFixture().records()
	if err != nil {
		t.Fatal(err)
	}
	otherSource := records[0]
	otherSource.Source = "Other Test Watch"
	if got := uniqueHealthRecords([]HealthRecord{records[0], records[0], records[1], otherSource}); len(got) != 3 {
		t.Fatalf("got %d, want 3", len(got))
	}
}

func TestCollectV2EmptyAndInvalid(t *testing.T) {
	u := &HealthcareCollectorUsecase{}
	b := HealthColumns{
		Metric: "heartRate", Value: []string{}, StartDate: []string{}, EndDate: []string{},
		Type: []string{}, Unit: []string{}, Duration: []string{}, Source: []string{}, Name: []string{},
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		body   []byte
		status int
	}{
		{raw, http.StatusOK},
		{[]byte(`{"metric":"heartRate"}`), http.StatusBadRequest},
		{append(append([]byte{}, raw...), []byte("{}")...), http.StatusBadRequest},
		{append(append([]byte{}, raw...), []byte(` "extra"`)...), http.StatusBadRequest},
		{[]byte(`{"metric":"heartRate","unknown":1}`), http.StatusBadRequest},
	} {
		w := httptest.NewRecorder()
		u.CollectV2(w, httptest.NewRequest(http.MethodPost, "/v2/healthcare-collect", bytes.NewReader(tc.body)))
		if w.Code != tc.status {
			t.Errorf("got %d want %d: %s", w.Code, tc.status, w.Body.String())
		}
		if w.Code == http.StatusOK && !strings.Contains(w.Body.String(), `"inserted":0`) {
			t.Errorf("unexpected empty response %s", w.Body.String())
		}
	}
}

func TestV2BulkLookupSQL(t *testing.T) {
	db, err := gorm.Open(postgres.Open("host=localhost user=test dbname=test sslmode=disable"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, records, err := healthColumnsFixture().records()
	if err != nil {
		t.Fatal(err)
	}
	sql, args := healthLookupQuery("h_heart_rates", true, records)
	if !strings.Contains(sql, "JOIN (VALUES") || !strings.Contains(sql, "CAST(? AS double precision)") || len(args) != 6 {
		t.Fatal("unexpected typed lookup")
	}
	insert := db.Table("h_heart_rates").Create(&records).Statement
	if !strings.Contains(insert.SQL.String(), "INSERT INTO") || !strings.Contains(insert.SQL.String(), "),(") {
		t.Fatalf("expected one multi-row insert: %s", insert.SQL.String())
	}
}

// SQL identifiers come from the metric allowlist; untrusted text must remain
// bound parameters in both the lookup and the insert.
func TestV2SQLParameters(t *testing.T) {
	db, err := gorm.Open(postgres.Open("host=localhost user=test dbname=test sslmode=disable"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	const untrusted = "watch' OR '1'='1"
	b := healthColumnsFixture()
	b.Metric = "sleep"
	b.Value[0] = untrusted
	b.Source[0] = untrusted
	b.Name[0] = untrusted
	table, records, err := b.records()
	if err != nil {
		t.Fatal(err)
	}
	sql, args := healthLookupQuery(table, false, records)
	if strings.Contains(sql, untrusted) || args[1] != untrusted || args[2] != untrusted {
		t.Fatal("lookup did not bind untrusted values")
	}
	stmt := db.Table(table).Create(&records).Statement
	if stmt.Error != nil {
		t.Fatal(stmt.Error)
	}
	if strings.Contains(stmt.SQL.String(), untrusted) {
		t.Fatal("insert interpolated untrusted values")
	}
	count := 0
	for _, arg := range stmt.Vars {
		if str, ok := arg.(string); ok && str == untrusted {
			count++
		}
	}
	if count != 3 {
		t.Fatalf("expected 3 bound untrusted values, got %d", count)
	}
}

func TestHealthColumnsRejectNullElements(t *testing.T) {
	raw, err := json.Marshal(healthColumnsFixture())
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{
		strings.Replace(string(raw), `"value":["72","73"]`, `"value":[null,"73"]`, 1),
		strings.Replace(string(raw), `"value":["72","73"]`, `"value":[72,"73"]`, 1),
		strings.Replace(string(raw), `"name":["Heart Rate","Heart Rate"]`, `"name":null`, 1),
	} {
		var b HealthColumns
		if err := json.Unmarshal([]byte(payload), &b); err == nil {
			t.Fatal("accepted non-string or null column")
		}
	}
}

func TestNumericDeduplication(t *testing.T) {
	b := healthColumnsFixture()
	b.Value[0] = "72.000"
	b.Value[1] = "7.2e1"
	b.StartDate[1] = b.StartDate[0]
	b.EndDate[1] = b.EndDate[0]
	_, rs, err := b.records()
	if err != nil {
		t.Fatal(err)
	}
	if len(uniqueHealthRecords(rs)) != 1 {
		t.Fatal("numeric aliases must deduplicate")
	}
	b.Value[0] = "NaN"
	if _, _, err = b.records(); err == nil {
		t.Fatal("expected invalid numeric values to fail")
	}
}

func TestV2OtherMetricsLegacyKeyAndFields(t *testing.T) {
	for _, tc := range []struct {
		metric, table, value, alias, sqlType string
		convert                              valueConverter
	}{
		{"sleep", "h_sleep_records", "Core", "Core", "text", nil},
		{"activeEnergy", "h_active_energies", "12.34", "12.340", "double precision", nil},
		{"restingEnergy", "h_resting_energies", "1.03", "1.030", "double precision", nil},
		{"mindfulMinute", "h_mindful_minutes", "2.34", "2.31", "double precision", convertStringToFloat},
		{"heartRateVariability", "h_heart_rate_variabilities", "35.34", "35.340", "double precision", nil},
		{"restingHeartRate", "h_resting_heart_rates", "61", "61.0", "double precision", nil},
		{"wristTemperature", "h_wrist_temperatures", "34.12", "34.120", "double precision", nil},
	} {
		t.Run(tc.metric, func(t *testing.T) {
			b := healthColumnsFixture()
			b.Metric = tc.metric
			if sampleType := map[string]string{"heartRateVariability": "Heart Rate Variability", "restingHeartRate": "Resting Heart Rate", "wristTemperature": "Wrist Temperature"}[tc.metric]; sampleType != "" {
				b.Type = []string{sampleType, sampleType}
			}
			b.Value[0] = tc.value
			b.Unit[0] = ""
			table, records, err := b.records()
			if err != nil || table != tc.table {
				t.Fatalf("table=%s err=%v", table, err)
			}
			legacy, err := buildHealthRecord(Item{Value: tc.value, StartTime: b.StartDate[0], EndTime: b.EndDate[0], Type: b.Type[0], Unit: b.Unit[0], Duration: b.Duration[0], Source: b.Source[0], Name: b.Name[0]}, tc.convert)
			if err != nil {
				t.Fatal(err)
			}
			if tc.metric != "sleep" {
				legacy.Value, err = canonicalHealthNumber(legacy.Value)
				if err != nil {
					t.Fatal(err)
				}
			}
			legacy.BaseModel = records[0].BaseModel
			if *legacy != records[0] {
				t.Fatal("record differs from legacy")
			}
			b.Value[0] = tc.alias
			_, again, err := b.records()
			if err != nil || recordKey(again[0]) != recordKey(records[0]) {
				t.Fatal("dedup key differs")
			}
			sql, _ := healthLookupQuery(table, tc.metric != "sleep", records)
			if !strings.Contains(sql, "FROM "+tc.table+" ") || !strings.Contains(sql, "CAST(? AS "+tc.sqlType+")") {
				t.Fatal("lookup table/type differs")
			}
		})
	}
}

func TestCategoryMetricOptionalUnitAndSource(t *testing.T) {
	for _, metric := range []string{"sleep", "mindfulMinute", "activeEnergy", "restingEnergy", "heartRate"} {
		t.Run(metric, func(t *testing.T) {
			b := healthColumnsFixture()
			b.Metric = metric
			b.Unit = nil
			b.Source = nil
			_, rs, err := b.records()
			if metric == "sleep" || metric == "mindfulMinute" {
				if err != nil || len(rs) != 2 || rs[0].Unit != "" || rs[1].Unit != "" || rs[0].Source != "" || rs[1].Source != "" {
					t.Fatal("unit and source must default to empty for category samples")
				}
				b.Unit = []string{"unexpected"}
				if _, _, err := b.records(); err == nil {
					t.Fatal("partial unit column must fail")
				}
			} else if err == nil {
				t.Fatal("numeric metric requires unit column")
			}
		})
	}
}

func TestMindfulMetricOptionalQuantity(t *testing.T) {
	b := healthColumnsFixture()
	b.Metric = "mindfulMinute"
	b.Value = nil
	b.Unit = nil
	b.Source = nil
	_, rs, err := b.records()
	if err != nil || len(rs) != 2 || rs[0].Value != "0" || rs[1].Value != "0" {
		t.Fatal("absent mindful quantity must match legacy zero")
	}
	b.Metric = "heartRate"
	_, _, err = b.records()
	if err == nil {
		t.Fatal("heart rate requires quantity")
	}
}

func TestNewHealthMetricsRejectWrongType(t *testing.T) {
	for _, metric := range []string{"heartRateVariability", "restingHeartRate", "wristTemperature"} {
		b := healthColumnsFixture()
		b.Metric = metric
		if _, _, err := b.records(); err == nil {
			t.Errorf("%s accepted a Heart Rate sample", metric)
		}
	}
}

func TestSleepWristTemperatureType(t *testing.T) {
	for _, name := range []string{"Sleep Wrist Temperature", "Wrist Temperature", "Sleeping Wrist Temperature", "Apple Sleeping Wrist Temperature"} {
		b := healthColumnsFixture()
		b.Metric = "wristTemperature"
		b.Type = []string{name, name}
		b.Value = []string{"34.2", "34.3"}
		b.Unit = []string{"°C", "°C"}
		table, records, err := b.records()
		if err != nil || table != "h_wrist_temperatures" || len(records) != 2 {
			t.Fatalf("type %q not accepted: %v", name, err)
		}
	}
	for _, name := range []string{"Body Temperature", "Heart Rate", ""} {
		b := healthColumnsFixture()
		b.Metric = "wristTemperature"
		b.Type = []string{name, name}
		if _, _, err := b.records(); err == nil {
			t.Fatalf("unexpected type %q accepted", name)
		}
	}
}
