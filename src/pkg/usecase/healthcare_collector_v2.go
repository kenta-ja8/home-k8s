package usecase

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kenta-ja8/home-k8s-app/pkg/logger"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// V2 accepts one metric at a time, with parallel lists from the same
// Find Health Samples result. The client need not construct a dictionary
// for every sample. All columns must have exactly the same length.
// healthStrings requires string elements, including explicit empty strings
// where the existing collector uses them. JSON null is never a sample value.
type healthStrings []string

func (s *healthStrings) UnmarshalJSON(data []byte) error {
	var values []*string
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	if values == nil {
		return errors.New("health column must be an array")
	}
	result := make(healthStrings, len(values))
	for i, value := range values {
		if value == nil {
			return errors.New("health column contains null")
		}
		result[i] = *value
	}
	*s = result
	return nil
}

type HealthColumns struct {
	Metric    string        `json:"metric"`
	Value     healthStrings `json:"value"`
	StartDate healthStrings `json:"startDate"`
	EndDate   healthStrings `json:"endDate"`
	Type      healthStrings `json:"type"`
	Unit      healthStrings `json:"unit"`
	Duration  healthStrings `json:"duration"`
	Source    healthStrings `json:"source"`
	Name      healthStrings `json:"name"`
}

const (
	maxHealthBody    = 4 << 20
	maxHealthSamples = 10000
	healthBatchSize  = 500
)

func (b HealthColumns) records() (string, []HealthRecord, error) {
	var table string
	var convert valueConverter
	var sampleType string
	switch b.Metric {
	case "heartRate":
		table = "h_heart_rates"
	case "sleep":
		table = "h_sleep_records"
	case "activeEnergy":
		table = "h_active_energies"
	case "restingEnergy":
		table = "h_resting_energies"
	case "mindfulMinute":
		table, convert = "h_mindful_minutes", convertStringToFloat
	case "heartRateVariability":
		table, sampleType = "h_heart_rate_variabilities", "Heart Rate Variability"
	case "restingHeartRate":
		table, sampleType = "h_resting_heart_rates", "Resting Heart Rate"
	case "wristTemperature":
		table, sampleType = "h_wrist_temperatures", "Sleep Wrist Temperature"
	default:
		return "", nil, errors.New("unsupported metric")
	}

	n := len(b.StartDate)
	if n > maxHealthSamples || len(b.Value) > maxHealthSamples {
		return "", nil, errors.New("too many samples")
	}
	// These legacy category collectors stored empty unit and source columns.
	// Preserve their representation and dedup keys even when Shortcuts
	// omits empty property lists. Explicit nonempty arrays remain supported.
	if b.Metric == "sleep" || b.Metric == "mindfulMinute" {
		if len(b.Unit) == 0 {
			b.Unit = make(healthStrings, n)
		}
		if len(b.Source) == 0 {
			b.Source = make(healthStrings, n)
		}
	}
	// Mindful Session is a category with no quantity; the legacy
	// convertStringToFloat("") stored zero while duration carries the length.
	if b.Metric == "mindfulMinute" && len(b.Value) == 0 {
		b.Value = make(healthStrings, n)
	}
	for _, col := range []struct {
		name string
		data []string
	}{
		{"value", b.Value}, {"startDate", b.StartDate}, {"endDate", b.EndDate},
		{"type", b.Type}, {"unit", b.Unit}, {"duration", b.Duration},
		{"source", b.Source}, {"name", b.Name},
	} {
		if col.data == nil || len(col.data) != n {
			return "", nil, fmt.Errorf("invalid column: %s", col.name)
		}
	}

	records := make([]HealthRecord, 0, n)
	for i := 0; i < n; i++ {
		// New collectors must not accept a different metric if a device
		// interprets an unsupported Find Health Sample type incorrectly.
		if sampleType != "" && !strings.EqualFold(b.Type[i], sampleType) &&
			!(b.Metric == "wristTemperature" && (strings.EqualFold(b.Type[i], "Wrist Temperature") || strings.EqualFold(b.Type[i], "Sleeping Wrist Temperature") || strings.EqualFold(b.Type[i], "Apple Sleeping Wrist Temperature"))) {
			return "", nil, fmt.Errorf("unexpected sample type at index %d", i)
		}
		r, err := buildHealthRecord(Item{
			Value: b.Value[i], StartTime: b.StartDate[i], EndTime: b.EndDate[i],
			Type: b.Type[i], Unit: b.Unit[i], Duration: b.Duration[i],
			Source: b.Source[i], Name: b.Name[i],
		}, convert)
		if err != nil {
			// Never include the user's sample data in errors or logs.
			return "", nil, fmt.Errorf("invalid sample at index %d", i)
		}
		if r.EndTime.Before(r.StartTime) {
			return "", nil, fmt.Errorf("end before start at index %d", i)
		}
		if b.Metric != "sleep" {
			value, err := canonicalHealthNumber(r.Value)
			if err != nil {
				return "", nil, fmt.Errorf("invalid numeric value at index %d", i)
			}
			r.Value = value
		}
		records = append(records, *r)
	}
	return table, records, nil
}

type healthKey struct {
	StartTime time.Time
	Value     string
	Source    string
}

// Numeric metrics use PostgreSQL double precision; textual forms such as
// "72.0", "72", and "-0" must use the same deduplication key as the DB.
func canonicalHealthNumber(value string) (string, error) {
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return "", errors.New("invalid numeric value")
	}
	if n == 0 {
		return "0", nil
	}
	return strconv.FormatFloat(n, 'g', -1, 64), nil
}

func recordKey(r HealthRecord) healthKey {
	// PostgreSQL and pgx store timestamps at microsecond precision.
	return healthKey{r.StartTime.UTC().Truncate(time.Microsecond), r.Value, r.Source}
}

func uniqueHealthRecords(records []HealthRecord) []HealthRecord {
	seen := make(map[healthKey]bool, len(records))
	out := make([]HealthRecord, 0, len(records))
	for _, record := range records {
		k := recordKey(record)
		if !seen[k] {
			seen[k] = true
			out = append(out, record)
		}
	}
	return out
}

// Join a typed VALUES relation instead of expanding tuple IN into hundreds
// of OR comparisons. PostgreSQL can hash-join it even without an index.
// table is selected by the fixed metric mapping, never request input.
func healthLookupQuery(table string, numeric bool, batch []HealthRecord) (string, []any) {
	valueType := "text"
	if numeric {
		valueType = "double precision"
	}
	rows := make([]string, 0, len(batch))
	args := make([]any, 0, len(batch)*3)
	for _, rec := range batch {
		rows = append(rows, "(CAST(? AS timestamptz), CAST(? AS "+valueType+"), CAST(? AS text))")
		args = append(args, rec.StartTime, rec.Value, rec.Source)
	}
	return "SELECT h.start_time, h.value, h.source FROM " + table + " AS h JOIN (VALUES " +
		strings.Join(rows, ",") + ") AS incoming(start_time,value,source) ON h.start_time=incoming.start_time AND h.value=incoming.value AND h.source=incoming.source", args
}

// CollectV2 is intentionally separate from the existing endpoint.
// Do not switch the iPhone automation until a real-device test confirms
// that the parallel lists preserve every sample and its properties.
func (u *HealthcareCollectorUsecase) CollectV2(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxHealthBody))
	dec.DisallowUnknownFields()
	var body HealthColumns
	if err := dec.Decode(&body); err != nil {
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
			return
		}
		// Log only a fixed error category, never JSON content, values or user-supplied field names.
		logger.Warn("health v2 rejected: invalid request (%T)", err)
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		logger.Warn("health v2 rejected: trailing or invalid JSON")
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	table, records, err := body.records()
	if err != nil {
		// records() reports only fixed validation reasons, known column names and sample indices.
		logger.Warn("health v2 rejected: %s", err.Error())
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	records = uniqueHealthRecords(records)
	inserted := 0
	if len(records) > 0 {
		// The DB logger on the old path prints values. Suppress it for v2.
		db := u.db.WithContext(r.Context()).Session(&gorm.Session{
			Logger: gormlogger.Default.LogMode(gormlogger.Silent),
		})
		err = db.Transaction(func(tx *gorm.DB) error {
			// Serialize concurrent v2 writes per metric without a schema change.
			// The table name is from the fixed switch above, never user input.
			// Every supported legacy path takes the same lock during rollout.
			if err := tx.Exec("LOCK TABLE " + table + " IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
				return err
			}
			for i := 0; i < len(records); i += healthBatchSize {
				end := min(i+healthBatchSize, len(records))
				batch := records[i:end]
				var existing []HealthRecord
				sql, args := healthLookupQuery(table, body.Metric != "sleep", batch)
				if err := tx.Raw(sql, args...).Scan(&existing).Error; err != nil {
					return err
				}
				seen := make(map[healthKey]bool, len(existing))
				for _, rec := range existing {
					if body.Metric != "sleep" {
						value, err := canonicalHealthNumber(rec.Value)
						if err != nil {
							return err
						}
						rec.Value = value
					}
					seen[recordKey(rec)] = true
				}
				newRecords := make([]HealthRecord, 0, len(batch))
				for _, rec := range batch {
					if !seen[recordKey(rec)] {
						newRecords = append(newRecords, rec)
					}
				}
				if len(newRecords) > 0 {
					if err := tx.Table(table).Create(&newRecords).Error; err != nil {
						return err
					}
					inserted += len(newRecords)
				}
			}
			return nil
		})
		if err != nil {
			http.Error(w, "failed to save samples", http.StatusInternalServerError)
			return
		}
	}
	// Operational counters only; never emit the health sample values.
	logger.Info("health v2 collected metric=%s received=%d inserted=%d", body.Metric, len(body.StartDate), inserted)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Received int `json:"received"`
		Inserted int `json:"inserted"`
	}{len(body.StartDate), inserted})
}
