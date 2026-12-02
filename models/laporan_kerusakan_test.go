package models

import (
	"sync"
	"testing"

	"gorm.io/gorm/schema"
)

func TestReportAIColumnsMatchPhase02A(t *testing.T) {
	report, err := schema.Parse(&LaporanKerusakan{}, &sync.Map{}, schema.NamingStrategy{SingularTable: true})
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]string{
		"AIProvider":         "ai_provider",
		"AIModel":            "ai_model",
		"AIConfidence":       "ai_confidence",
		"AIConfidenceType":   "ai_confidence_type",
		"AIDamageType":       "ai_damage_type",
		"AISeverityEstimate": "ai_severity_estimate",
		"AIDetections":       "ai_detections",
		"AIRequestedEngine":  "ai_requested_engine",
		"AIFallbackUsed":     "ai_fallback_used",
		"AIFallbackReason":   "ai_fallback_reason",
	}
	for name, column := range want {
		field := report.LookUpField(name)
		if field == nil {
			t.Errorf("embedded field %s is missing", name)
		} else if field.DBName != column || report.FieldsByDBName[column] != field {
			t.Errorf("%s: GORM column %q, want %q", name, field.DBName, column)
		}
	}
}
