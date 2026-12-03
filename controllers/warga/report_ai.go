package warga

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"backend-jalan-rusak/models"
)

const maxAIDetectionsBytes = 32 * 1024

func parseReportAI(postForm func(string) string) (models.ReportAI, error) {
	var ai models.ReportAI
	get := func(name string) string { return strings.TrimSpace(postForm(name)) }

	ai.AIModel = get("ai_model")
	if err := validateAIText("ai_model", ai.AIModel, 100); err != nil {
		return ai, err
	}

	provider := strings.ToLower(get("ai_provider"))
	var modelProvider string
	switch name := strings.ToLower(ai.AIModel); {
	case strings.HasPrefix(name, "yolo"):
		modelProvider = "yolo"
	case strings.HasPrefix(name, "groq_"):
		modelProvider = "groq"
	}
	if provider == "" {
		provider = modelProvider
	} else if modelProvider != "" && provider != modelProvider {
		return ai, fmt.Errorf("ai_provider tidak sesuai dengan ai_model")
	}
	if provider != "" {
		if !validAIEngine(provider) {
			return ai, fmt.Errorf("ai_provider harus yolo atau groq")
		}
		ai.AIProvider = &provider
	}

	if value := get("ai_confidence"); value != "" {
		confidence, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(confidence) || math.IsInf(confidence, 0) || confidence < 0 || confidence > 1 {
			return ai, fmt.Errorf("ai_confidence harus berupa angka finite antara 0 dan 1")
		}
		ai.AIConfidence = &confidence
	}
	confidenceType := strings.ToLower(get("ai_confidence_type"))
	if confidenceType == "" && ai.AIConfidence != nil {
		switch provider {
		case "yolo":
			confidenceType = "model_score"
		case "groq":
			confidenceType = "self_reported"
		}
	}
	if confidenceType != "" {
		if confidenceType != "model_score" && confidenceType != "self_reported" {
			return ai, fmt.Errorf("ai_confidence_type harus model_score atau self_reported")
		}
		if (provider == "yolo" && confidenceType != "model_score") ||
			(provider == "groq" && confidenceType != "self_reported") {
			return ai, fmt.Errorf("ai_confidence_type tidak sesuai dengan ai_provider")
		}
		ai.AIConfidenceType = &confidenceType
	}

	damageType := get("ai_damage_type")
	if damageType == "" {
		damageType = get("ai_label")
	}
	if err := validateAIText("ai_damage_type", damageType, 150); err != nil {
		return ai, err
	}
	if damageType != "" {
		ai.AIDamageType = &damageType
	}

	estimate := strings.ToLower(get("ai_severity_estimate"))
	if estimate == "" && ai.AIModel != "" && ai.AIConfidence != nil {
		// Mobile lama mengirim estimasi pada field severity bersama model dan confidence.
		legacy := strings.ToLower(get("severity"))
		if models.ValidSeverity(legacy) {
			estimate = legacy
		}
	}
	if estimate != "" && estimate != "belum_dinilai" {
		if !models.ValidSeverity(estimate) {
			return ai, fmt.Errorf("ai_severity_estimate harus ringan, sedang, berat, atau belum_dinilai")
		}
		ai.AISeverityEstimate = &estimate
	}

	detections := postForm("ai_detections")
	if len(detections) > maxAIDetectionsBytes {
		return ai, fmt.Errorf("ai_detections maksimal 32 KiB")
	}
	if detections = strings.TrimSpace(detections); detections != "" && detections != "null" {
		var items []json.RawMessage
		if err := json.Unmarshal([]byte(detections), &items); err != nil {
			return ai, fmt.Errorf("ai_detections harus berupa array JSON")
		}
		for _, item := range items {
			if item[0] != '{' {
				return ai, fmt.Errorf("item ai_detections harus berupa objek JSON")
			}
		}
		ai.AIDetections = json.RawMessage(detections)
	}

	requestedEngine := strings.ToLower(get("ai_requested_engine"))
	if requestedEngine != "" {
		if !validAIEngine(requestedEngine) {
			return ai, fmt.Errorf("ai_requested_engine harus yolo atau groq")
		}
		ai.AIRequestedEngine = &requestedEngine
	}
	fallback := false
	switch strings.ToLower(get("ai_fallback_used")) {
	case "":
	case "true", "1":
		fallback = true
		ai.AIFallbackUsed = &fallback
	case "false", "0":
		ai.AIFallbackUsed = &fallback
	default:
		return ai, fmt.Errorf("ai_fallback_used harus berupa boolean")
	}
	if reason := get("ai_fallback_reason"); reason != "" {
		if !fallback {
			return ai, fmt.Errorf("ai_fallback_reason memerlukan ai_fallback_used=true")
		}
		if err := validateAIText("ai_fallback_reason", reason, 255); err != nil {
			return ai, err
		}
		ai.AIFallbackReason = &reason
	}
	if provider != "" && requestedEngine != "" && fallback != (provider != requestedEngine) {
		return ai, fmt.Errorf("ai_fallback_used tidak sesuai dengan ai_provider dan ai_requested_engine")
	}
	return ai, nil
}

func validAIEngine(engine string) bool {
	return engine == "yolo" || engine == "groq"
}

func validateAIText(field, value string, limit int) error {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > limit {
		return fmt.Errorf("%s harus berupa teks UTF-8 maksimal %d karakter", field, limit)
	}
	return nil
}
