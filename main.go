package main

import (
	"log"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/middlewares"
	"backend-jalan-rusak/routes"
	"backend-jalan-rusak/utils"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
)

func main() {
	if err := godotenv.Load(); err != nil {
		log.Println("File .env tidak dapat dimuat. Backend menggunakan environment proses.")
	}
	if err := utils.ValidateJWTConfig(); err != nil {
		log.Fatal(err)
	}
	config.InitCloudinary()
	config.ConnectDatabase()

	// Guard konfigurasi CORS mode production: fail-closed saat startup jika allowlist kosong/invalid
	if err := middlewares.ValidateCORSConfig(); err != nil {
		log.Fatalf("Fatal: %v", err)
	}

	r := gin.New()
	r.Use(gin.LoggerWithConfig(gin.LoggerConfig{SkipQueryString: true}), gin.Recovery())

	r.Use(middlewares.CORSMiddleware())

	r.GET("/ping", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"message": "pong",
		})
	})

	r.Static("/uploads", utils.LocalMediaDir())
	routes.SetupRoutes(r)

	r.Run()
}
