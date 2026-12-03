package warga

import (
	"strings"
	"testing"
)

func TestParseReportAI(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields map[string]string
		field  string
	}{
		{"unknown provider", map[string]string{"ai_provider": "unknown"}, "ai_provider"},
		{"provider and model differ", map[string]string{"ai_provider": "yolo", "ai_model": "groq_test"}, "ai_provider"},
		{"Groq score labeled YOLO", map[string]string{"ai_provider": "groq", "ai_confidence_type": "model_score"}, "ai_confidence_type"},
		{"nan", map[string]string{"ai_confidence": "NaN"}, "ai_confidence"},
		{"infinite", map[string]string{"ai_confidence": "+Inf"}, "ai_confidence"},
		{"out of range", map[string]string{"ai_confidence": "1.00001"}, "ai_confidence"},
		{"invalid score kind", map[string]string{"ai_confidence_type": "calibrated"}, "ai_confidence_type"},
		{"invalid estimate", map[string]string{"ai_severity_estimate": "kritis"}, "ai_severity_estimate"},
		{"invalid JSON", map[string]string{"ai_detections": "[{"}, "ai_detections"},
		{"object instead of array", map[string]string{"ai_detections": "{}"}, "ai_detections"},
		{"null item", map[string]string{"ai_detections": "[null]"}, "ai_detections"},
		{"oversized array", map[string]string{"ai_detections": strings.Repeat(" ", maxAIDetectionsBytes) + "[]"}, "ai_detections"},
		{"unknown engine", map[string]string{"ai_requested_engine": "other"}, "ai_requested_engine"},
		{"invalid boolean", map[string]string{"ai_fallback_used": "yes"}, "ai_fallback_used"},
		{"reason without fallback", map[string]string{"ai_fallback_used": "false", "ai_fallback_reason": "timeout"}, "ai_fallback_reason"},
		{"inconsistent fallback", map[string]string{"ai_requested_engine": "groq", "ai_provider": "yolo"}, "ai_fallback_used"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseReportAI(func(field string) string { return tc.fields[field] })
			if err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("expected error for %s, got %v", tc.field, err)
			}
		})
	}

	t.Run("manual multipart ignores severity", func(t *testing.T) {
		ai, err := parseReportAI(func(field string) string {
			if field == "severity" {
				return "berat"
			}
			return ""
		})
		if err != nil || ai.AISeverityEstimate != nil || ai.AIProvider != nil || ai.AIFallbackUsed != nil {
			t.Fatalf("unexpected manual metadata: %+v, %v", ai, err)
		}
	})
	t.Run("modern sentinel takes precedence over legacy estimate", func(t *testing.T) {
		fields := map[string]string{
			"ai_model": "groq_test", "ai_confidence": "0",
			"ai_severity_estimate": "belum_dinilai", "severity": "berat",
			"ai_fallback_used": "false",
		}
		ai, err := parseReportAI(func(field string) string { return fields[field] })
		if err != nil || ai.AISeverityEstimate != nil || ai.AIProvider == nil || *ai.AIProvider != "groq" ||
			ai.AIConfidence == nil || *ai.AIConfidence != 0 || ai.AIConfidenceType == nil || *ai.AIConfidenceType != "self_reported" ||
			ai.AIFallbackUsed == nil || *ai.AIFallbackUsed {
			t.Fatalf("unexpected metadata: %+v, %v", ai, err)
		}
	})
}
