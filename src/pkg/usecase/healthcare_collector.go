package usecase

import (
	"strconv"
	"strings"
	"time"

	"github.com/kenta-ja8/home-k8s-app/pkg/repository"
	"github.com/pkg/errors"
	"gorm.io/gorm"
)

type HealthcareCollectorUsecase struct {
	db *gorm.DB
}

func NewHealthcareCollectorUsecase(
	db *gorm.DB,
) *HealthcareCollectorUsecase {
	return &HealthcareCollectorUsecase{
		db: db,
	}
}

type Item struct {
	Value     string `json:"value"`
	StartTime string `json:"startDate"`
	EndTime   string `json:"endDate"`
	Type      string `json:"type"`
	Unit      string `json:"unit"`
	Duration  string `json:"duration"`
	Source    string `json:"source"`
	Name      string `json:"name"`
}
type HealthRecord struct {
	repository.BaseModel
	Value           string
	StartTime       time.Time
	EndTime         time.Time
	TypeCode        string
	Unit            string
	Duration        string
	DurationSeconds string
	Source          string
	Name            string
}

type valueConverter func(string) (string, error)

func convertDurationToSeconds(val string) (string, error) {
	if val == "" {
		return "0", nil
	}

	// hh:mm:ss
	parts := strings.Split(val, ":")

	seconds, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil {
		return "", err
	}
	minutes := 0
	if len(parts) > 1 {
		minutes, err = strconv.Atoi(parts[len(parts)-2])
		if err != nil {
			return "", err
		}
	}
	hours := 0
	if len(parts) > 2 {
		hours, err = strconv.Atoi(parts[len(parts)-3])
		if err != nil {
			return "", err
		}
	}

	totalSecontds := hours*60*60 + minutes*60 + seconds
	return strconv.Itoa(totalSecontds), nil
}

func convertStringToFloat(val string) (string, error) {
	if val == "" {
		return "0", nil
	}
	f, err := strconv.ParseFloat(val, 64)
	if err != nil {
		return "", err
	}
	return strconv.FormatFloat(f, 'f', 1, 64), nil
}

func identityConverter(val string) (string, error) {
	return val, nil
}

func buildHealthRecord(item Item, convert valueConverter) (*HealthRecord, error) {
	if convert == nil {
		convert = identityConverter
	}
	startTime, err := time.Parse(time.RFC3339, item.StartTime)
	if err != nil {
		return nil, errors.Wrap(err, "failed to parse start time")
	}
	endTime, err := time.Parse(time.RFC3339, item.EndTime)
	if err != nil {
		return nil, errors.Wrap(err, "failed to parse end time")
	}
	durationSeconds, err := convertDurationToSeconds(item.Duration)
	if err != nil {
		return nil, errors.Wrap(err, "failed to parse duration")
	}
	value, err := convert(item.Value)
	if err != nil {
		return nil, errors.Wrap(err, "failed to convert value")
	}
	return &HealthRecord{
		BaseModel:       repository.NewBaseModel(),
		Value:           value,
		StartTime:       startTime,
		EndTime:         endTime,
		TypeCode:        item.Type,
		Unit:            item.Unit,
		Duration:        item.Duration,
		DurationSeconds: durationSeconds,
		Source:          item.Source,
		Name:            item.Name,
	}, nil
}
