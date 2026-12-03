package services

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"backend-jalan-rusak/utils"
)

const (
	groqEndpoint        = "https://api.groq.com/openai/v1/chat/completions"
	groqModel           = "qwen/qwen3.8-27b"
	groqResponseLimit   = 64 * 1024
	groqImagePixelLimit = 16 * 1024 * 1024
)

var (
	ErrGroqUnavailable      = errors.New("groq unavailable")
	ErrGroqInvalidPhoto     = errors.New("invalid photo")
	ErrGroqPhotoTooLarge    = errors.New("photo too large")
	ErrGroqUnsupportedPhoto = errors.New("unsupported photo format")
	ErrGroqUpstream         = errors.New("groq upstream error")
	ErrGroqRateLimited      = errors.New("groq temporarily rate limited")
)

var groqClient = &http.Client{
	Timeout: 30 * time.Second,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type RoadDamageAnalysis struct {
	IsRoad      bool    `json:"is_road"`
	DamageType  string  `json:"damage_type"`
	Severity    string  `json:"severity"`
	Confidence  float64 `json:"confidence"`
	Description string  `json:"description"`
	AIModel     string  `json:"ai_model"`
}

func AnalyzeRoadDamage(ctx context.Context, photo []byte) (RoadDamageAnalysis, error) {
	return analyzeRoadDamage(ctx, photo, os.Getenv("GROQ_API_KEY"), groqEndpoint, groqClient)
}

func analyzeRoadDamage(ctx context.Context, photo []byte, apiKey, endpoint string, client *http.Client) (RoadDamageAnalysis, error) {
	var result RoadDamageAnalysis
	if err := ctx.Err(); err != nil {
		return result, err
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return result, ErrGroqUnavailable
	}
	if len(photo) == 0 {
		return result, ErrGroqInvalidPhoto
	}
	if len(photo) > utils.MaxUploadImageSizeBytes {
		return result, ErrGroqPhotoTooLarge
	}
	mime := http.DetectContentType(photo)
	switch mime {
	case "image/jpeg", "image/png":
	default:
		return result, ErrGroqUnsupportedPhoto
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(photo))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > groqImagePixelLimit/config.Height {
		return result, ErrGroqInvalidPhoto
	}
	if _, _, err := image.Decode(bytes.NewReader(photo)); err != nil {
		return result, ErrGroqInvalidPhoto
	}

	body, err := json.Marshal(map[string]any{
		"model": groqModel,
		"messages": []map[string]any{{
			"role": "user",
			"content": []map[string]any{
				{"type": "text", "text": groqPrompt},
				{"type": "image_url", "image_url": map[string]string{
					"url": "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(photo),
				}},
			},
		}},
		"temperature":           0.1,
		"max_completion_tokens": 500,
		"response_format":       map[string]string{"type": "json_object"},
	})
	if err != nil {
		return result, ErrGroqUpstream
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return result, ErrGroqUpstream
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return result, classifyGroqError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return result, ErrGroqRateLimited
	}
	if resp.StatusCode != http.StatusOK || resp.ContentLength > groqResponseLimit {
		return result, ErrGroqUpstream
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, groqResponseLimit+1))
	if err != nil {
		return result, classifyGroqError(err)
	}
	if len(data) > groqResponseLimit {
		return result, ErrGroqUpstream
	}

	var envelope struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil || len(envelope.Choices) == 0 {
		return result, ErrGroqUpstream
	}

	content := strings.TrimSpace(envelope.Choices[0].Message.Content)
	if strings.HasPrefix(content, "```") && strings.HasSuffix(content, "```") {
		content = strings.TrimSuffix(strings.TrimPrefix(content, "```"), "```")
		content = strings.TrimPrefix(content, "json")
	}
	var analysis struct {
		IsRoad      *bool    `json:"is_road"`
		ClassName   string   `json:"class_name"`
		Severity    string   `json:"severity"`
		Confidence  *float64 `json:"confidence"`
		Description string   `json:"keterangan"`
	}
	if err := json.Unmarshal([]byte(content), &analysis); err != nil || analysis.IsRoad == nil ||
		analysis.Confidence == nil || *analysis.Confidence < 0 || *analysis.Confidence > 1 {
		return result, ErrGroqUpstream
	}
	className := strings.TrimSpace(analysis.ClassName)
	switch className {
	case "alligator cracking", "edge cracking", "longitudinal cracking", "patching", "pothole", "rutting", "transverse cracking", "none":
	default:
		return result, ErrGroqUpstream
	}
	severity := strings.ToLower(strings.TrimSpace(analysis.Severity))
	switch severity {
	case "ringan", "sedang", "berat", "belum_dinilai":
	default:
		return result, ErrGroqUpstream
	}
	if (!*analysis.IsRoad && className != "none") ||
		(className == "none" && (severity != "belum_dinilai" || *analysis.Confidence != 0)) {
		return result, ErrGroqUpstream
	}
	description := strings.TrimSpace(analysis.Description)
	if description == "" || len(description) > 2048 {
		return result, ErrGroqUpstream
	}

	return RoadDamageAnalysis{
		IsRoad:      *analysis.IsRoad,
		DamageType:  className,
		Severity:    severity,
		Confidence:  *analysis.Confidence,
		Description: description,
		AIModel:     "groq_" + strings.TrimPrefix(groqModel, "qwen/"),
	}, nil
}

func classifyGroqError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	default:
		return ErrGroqUpstream
	}
}

const groqPrompt = `
Anda adalah sistem inspeksi dan klasifikasi kerusakan jalan pintar ROADIS.

Analisis gambar jalan yang diberikan. Tentukan satu jenis kerusakan
jalan yang paling dominan berdasarkan kondisi visual gambar.

Pilih SATU kategori berikut. Nama class_name HARUS PERSIS
sesuai daftar ini:

1. alligator cracking
   Nama: Retak Buaya
   Ciri: Retakan saling terhubung menyerupai kulit buaya.

2. edge cracking
   Nama: Retak Tepi
   Ciri: Retakan pada bagian pinggir jalan.

3. longitudinal cracking
   Nama: Retak Memanjang
   Ciri: Retakan memanjang sejajar arah jalan.

4. patching
   Nama: Tambalan
   Ciri: Bagian permukaan jalan yang pernah ditambal.

5. pothole
   Nama: Lubang Jalan
   Ciri: Lubang atau cekungan pada permukaan jalan.

6. rutting
   Nama: Jalan Bergelombang
   Ciri: Alur roda atau deformasi permukaan jalan.

7. transverse cracking
   Nama: Retak Melintang
   Ciri: Retakan melintang memotong arah jalan.

ATURAN:
- Periksa terlebih dahulu apakah gambar benar-benar menunjukkan permukaan jalan (aspal, beton, tanah, atau paving). Jika BUKAN jalan (misal bantal, kasur, tembok, wajah, benda dalam ruangan), set "is_road": false dan "class_name": "none".
- Pilih hanya satu kategori kerusakan yang paling dominan.
- Tentukan tingkat keparahan "severity" secara objektif sesuai kondisi nyata pada foto (JANGAN selalu memilih "berat"):
  * "ringan": retak rambut, tambalan tipis, atau lubang kecil/dangkal yang belum membahayakan.
  * "sedang": retak buaya, bergelombang, atau beberapa lubang ukuran sedang.
  * "berat": lubang sangat besar/dalam, jalan amblas, atau kerusakan parah yang sangat membahayakan pengendara.
- Jangan mengarang kerusakan yang tidak terlihat.
- Gunakan nama class_name persis seperti daftar di atas.
- Jika gambar bukan jalan atau tidak ditemukan kerusakan, gunakan class_name "none".
- Confidence berupa angka antara 0.0 sampai 1.0.
- Keterangan menggunakan bahasa Indonesia.

Kembalikan HANYA JSON valid dengan format (contoh untuk kerusakan ringan):

{
  "is_road": true,
  "class_name": "longitudinal cracking",
  "display_name": "Retak Memanjang",
  "severity": "ringan",
  "confidence": 0.90,
  "keterangan": "Terlihat retak memanjang tipis pada permukaan jalan."
}

Jika bukan foto jalan atau tidak ditemukan kerusakan:

{
  "is_road": false,
  "class_name": "none",
  "display_name": "Tidak Terdeteksi Kerusakan",
  "severity": "belum_dinilai",
  "confidence": 0.0,
  "keterangan": "Gambar bukan permukaan jalan atau tidak ditemukan kerusakan."
}
`
