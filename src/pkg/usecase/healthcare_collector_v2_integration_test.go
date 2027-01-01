package usecase

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// Run only against an isolated, disposable PostgreSQL test database:
// HEALTH_V2_TEST_DSN='host=127.0.0.1 ...' go test ./pkg/usecase -run TestCollectV2Postgres -v
// All test data lives in a connection-local temporary table; no permanent
// schema or records are modified. The production DSN must never be used.
func TestCollectV2Postgres(t *testing.T) {
	dsn := os.Getenv("HEALTH_V2_TEST_DSN")
	if dsn == "" {
		t.Skip("requires an isolated PostgreSQL test server")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)
	if err := db.Exec(`CREATE TEMP TABLE h_heart_rates (
        id text PRIMARY KEY, created_at timestamptz, updated_at timestamptz,
        value double precision, start_time timestamptz NOT NULL, end_time timestamptz NOT NULL,
        type_code text, unit text, duration text, duration_seconds integer, source text NOT NULL,
        name text
    )`).Error; err != nil {
		t.Fatal(err)
	}
	// Prove the table resolves to our temp schema before calling the handler.
	var temporary bool
	if err := db.Raw(`SELECT relpersistence = 't' FROM pg_class WHERE oid = 'h_heart_rates'::regclass`).Scan(&temporary).Error; err != nil || !temporary {
		t.Fatal("temporary table not selected")
	}
	u := &HealthcareCollectorUsecase{db: db}
	const size = 1001
	b := HealthColumns{Metric: "heartRate"}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < size; i++ {
		at := base.Add(time.Duration(i) * time.Minute)
		b.Value = append(b.Value, fmt.Sprint(70+i%7))
		b.StartDate = append(b.StartDate, at.Format(time.RFC3339))
		b.EndDate = append(b.EndDate, at.Add(time.Second).Format(time.RFC3339))
		b.Type = append(b.Type, "Heart Rate")
		b.Unit = append(b.Unit, "count/min")
		b.Duration = append(b.Duration, "00:00:01")
		b.Source = append(b.Source, "Synthetic Watch")
		b.Name = append(b.Name, "Heart Rate")
	}
	request := func(body HealthColumns, want int) {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		u.CollectV2(w, httptest.NewRequest(http.MethodPost, "/v2/healthcare-collect", bytes.NewReader(data)))
		if w.Code != http.StatusOK {
			t.Fatalf("response status %d", w.Code)
		}
		var response struct {
			Received int
			Inserted int
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.Received != len(body.Value) || response.Inserted != want {
			t.Fatalf("received %d inserted %d; want %d / %d", response.Received, response.Inserted, len(body.Value), want)
		}
	}
	request(b, size)
	request(b, 0)
	b.Value[0] = "70.000"
	request(b, 0)
	b.Source[0] = "Another Synthetic Watch"
	request(b, 1)
	var count int64
	if err := db.Table("h_heart_rates").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != size+1 {
		t.Fatalf("count=%d; want %d", count, size+1)
	}

}

func TestCollectV2PostgresOtherMetrics(t *testing.T) {
	dsn := os.Getenv("HEALTH_V2_TEST_DSN")
	if dsn == "" {
		t.Skip("requires an isolated PostgreSQL test server")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)
	u := &HealthcareCollectorUsecase{db: db}
	for _, tc := range []struct {
		metric, table, sqlType, value, second, alias string
		convert                                      valueConverter
	}{
		{"activeEnergy", "h_active_energies", "double precision", "12.34", "11.20", "12.3400", nil},
		{"restingEnergy", "h_resting_energies", "double precision", "1.03", "2.01", "1.030", nil},
		{"sleep", "h_sleep_records", "text", "Core", "Deep", "Core", nil},
		{"mindfulMinute", "h_mindful_minutes", "double precision", "2.34", "3.14", "2.31", convertStringToFloat},
		{"heartRateVariability", "h_heart_rate_variabilities", "double precision", "32.5", "34.5", "32.50", nil},
		{"restingHeartRate", "h_resting_heart_rates", "double precision", "61", "62", "61.0", nil},
		{"wristTemperature", "h_wrist_temperatures", "double precision", "34.12", "35.12", "34.120", nil},
	} {
		t.Run(tc.metric, func(t *testing.T) {
			// Static table/type constants above; verify table is temporary before writes.
			if err := db.Exec(fmt.Sprintf(`CREATE TEMP TABLE %s (
				id text PRIMARY KEY, created_at timestamptz, updated_at timestamptz,
				value %s, start_time timestamptz NOT NULL, end_time timestamptz NOT NULL,
				type_code text, unit text, duration text, duration_seconds integer, source text,
				name text)`, tc.table, tc.sqlType)).Error; err != nil {
				t.Fatal(err)
			}
			var temp bool
			if err := db.Raw("SELECT relpersistence='t' FROM pg_class WHERE oid=CAST(? AS regclass)", tc.table).Scan(&temp).Error; err != nil || !temp {
				t.Fatal("temp table not selected")
			}
			b := healthColumnsFixture()
			b.Metric = tc.metric
			if sampleType := map[string]string{"heartRateVariability": "Heart Rate Variability", "restingHeartRate": "Resting Heart Rate", "wristTemperature": "Wrist Temperature"}[tc.metric]; sampleType != "" {
				b.Type = []string{sampleType, sampleType}
			}
			b.Value = []string{tc.value, tc.second}
			b.Unit = []string{"", ""}
			legacy := Item{Value: b.Value[0], StartTime: b.StartDate[0], EndTime: b.EndDate[0], Type: b.Type[0], Unit: b.Unit[0], Duration: b.Duration[0], Source: b.Source[0], Name: b.Name[0]}
			// Seed a previously stored row directly to preserve the regression
			// check against historical data without the retired V1 endpoint.
			record, err := buildHealthRecord(legacy, tc.convert)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Table(tc.table).Create(record).Error; err != nil {
				t.Fatal(err)
			}
			request := func(want int) {
				t.Helper()
				data, err := json.Marshal(b)
				if err != nil {
					t.Fatal(err)
				}
				w := httptest.NewRecorder()
				u.CollectV2(w, httptest.NewRequest(http.MethodPost, "/v2/healthcare-collect", bytes.NewReader(data)))
				var response struct{ Received, Inserted int }
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Received != 2 || response.Inserted != want {
					t.Fatalf("status=%d received=%d inserted=%d want=%d", w.Code, response.Received, response.Inserted, want)
				}
			}
			request(1)
			b.Value[0] = tc.alias
			request(0)
			var n int64
			if err := db.Table(tc.table).Count(&n).Error; err != nil || n != 2 {
				t.Fatalf("count=%d want=2", n)
			}
		})
	}
}
