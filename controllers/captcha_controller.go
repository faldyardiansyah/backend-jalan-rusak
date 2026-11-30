package controllers

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type captchaEntry struct {
	answer    string
	expiresAt time.Time
}

var (
	captchaStore = make(map[string]captchaEntry)
	captchaMu    sync.RWMutex
)

func randomInt(max int64) int64 {
	n, err := rand.Int(rand.Reader, big.NewInt(max))
	if err != nil {
		return time.Now().UnixNano() % max
	}
	return n.Int64()
}

func randomHex(bytesLen int) string {
	b := make([]byte, bytesLen)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// GetCaptcha menghasilkan soal matematika sederhana beserta captcha_id untuk registrasi.
func GetCaptcha(c *gin.Context) {
	a := randomInt(15) + 3 // 3..17
	b := randomInt(10) + 1 // 1..10

	var question string
	var ans int64
	if randomInt(2) == 0 {
		question = fmt.Sprintf("%d + %d = ?", a, b)
		ans = a + b
	} else {
		if a < b {
			a, b = b, a
		}
		question = fmt.Sprintf("%d - %d = ?", a, b)
		ans = a - b
	}

	id := randomHex(16)
	now := time.Now()

	captchaMu.Lock()
	for k, v := range captchaStore {
		if now.After(v.expiresAt) {
			delete(captchaStore, k)
		}
	}
	captchaStore[id] = captchaEntry{
		answer:    fmt.Sprintf("%d", ans),
		expiresAt: now.Add(5 * time.Minute),
	}
	captchaMu.Unlock()

	c.JSON(http.StatusOK, gin.H{
		"status": "success",
		"data": gin.H{
			"captcha_id": id,
			"question":   question,
		},
	})
}

// VerifyCaptcha memvalidasi jawaban CAPTCHA dan langsung menghapusnya (one-time use).
func VerifyCaptcha(captchaID, answer string) bool {
	id := strings.TrimSpace(captchaID)
	ans := strings.TrimSpace(answer)
	if id == "" || ans == "" {
		return false
	}

	captchaMu.Lock()
	entry, ok := captchaStore[id]
	if ok {
		delete(captchaStore, id)
	}
	captchaMu.Unlock()

	if !ok || time.Now().After(entry.expiresAt) {
		return false
	}

	return ans == entry.answer
}
