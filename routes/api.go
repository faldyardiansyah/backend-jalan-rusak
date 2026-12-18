package routes

import (
	"backend-jalan-rusak/controllers"
	adminController "backend-jalan-rusak/controllers/admin"
	superAdminController "backend-jalan-rusak/controllers/superadmin"
	wargaController "backend-jalan-rusak/controllers/warga"
	"backend-jalan-rusak/middlewares"

	"github.com/gin-gonic/gin"
)

func SetupRoutes(r *gin.Engine) {

	public := r.Group("/api")
	{
		public.GET("/captcha", controllers.GetCaptcha)
		public.POST("/register/send-otp", controllers.SendRegisterOTP)
		public.POST("/register", controllers.Register)
		public.POST("/login", controllers.Login)
		public.POST("/auth/google", controllers.GoogleLogin)
		public.POST("/forgot-password", controllers.RequestPasswordReset)
		public.POST("/reset-password", controllers.ResetPassword)
		public.GET("/health", controllers.HealthCheck)
	}

	api := r.Group("/api")
	api.Use(middlewares.AuthMiddleware())
	{
		api.GET("/chat/attachments/:chat_id", controllers.GetLampiranChatWarga)

		warga := api.Group("/warga")
		warga.Use(middlewares.RequireRole("warga"))
		{
			warga.GET("/wilayah", superAdminController.GetAllWilayah)
			warga.GET("/laporan", wargaController.GetRiwayatLaporan)
			warga.POST("/laporan", wargaController.CreateLaporan)
			warga.GET("/laporan/riwayat", wargaController.GetRiwayatLaporan)
			warga.GET("/laporan/peta", wargaController.GetAllLaporanPeta)
			warga.GET("/laporan/peta/:id", wargaController.GetPublicLaporanByID)
			warga.GET("/laporan/:id", wargaController.GetLaporanByID)
			warga.GET("/laporan/:id/chat", controllers.GetChatByLaporanID)
			warga.POST("/laporan/:id/chat", controllers.SendPesanWarga)
			warga.GET("/cek-jalan", wargaController.CekJalan)
			warga.POST("/ai/analyze", wargaController.AnalyzeRoadDamage)
			warga.DELETE("/laporan/:id", wargaController.DeleteLaporanWarga)
		}

		admin := api.Group("/admin")
		admin.Use(middlewares.RequireRole("admin_pemdes", "admin_pu", "super_admin"))
		{
			admin.GET("/dashboard", adminController.GetDashboardStats)
			admin.GET("/wilayah", superAdminController.GetAllWilayah)
			admin.GET("/laporan", adminController.GetAllLaporan)
			admin.GET("/laporan/export", adminController.ExportLaporanCSV)
			admin.GET("/laporan/export/csv", adminController.ExportLaporanCSV)
			admin.GET("/laporan/export/xlsx", adminController.ExportLaporanXLSX)
			admin.GET("/laporan/export/excel", adminController.ExportLaporanXLSX)
			admin.GET("/laporan/export/pdf", adminController.ExportLaporanPDF)
			admin.GET("/laporan/:id", adminController.GetLaporanByID)
			admin.GET("/laporan/:id/status-history", adminController.GetRiwayatStatusLaporan)
			admin.GET("/laporan/:id/riwayat-status", adminController.GetRiwayatStatusLaporan)
			admin.PUT("/laporan/:id/status", adminController.UpdateStatusLaporan)
			admin.PUT("/laporan/:id/severity", adminController.UpdateSeverityLaporan)
			admin.GET("/laporan/:id/severity-history", adminController.GetRiwayatPenilaianSeverity)
			admin.GET("/map/laporan", adminController.GetMapLaporan)
			admin.GET("/chat", controllers.GetAdminInbox)
			admin.GET("/laporan/:id/chat", controllers.GetChatByLaporanID)
			admin.PUT("/chat/:chat_id", controllers.ReplyPesanAdmin)
		}

		superadmin := api.Group("/superadmin")
		superadmin.Use(middlewares.RequireRole("super_admin"))
		{
			superadmin.GET("/users", superAdminController.GetAllUsers)
			superadmin.POST("/users", superAdminController.CreateUser)
			superadmin.GET("/users/:id", superAdminController.ShowUser)
			superadmin.PUT("/users/:id", superAdminController.UpdateUser)
			superadmin.DELETE("/users/:id", superAdminController.DeleteUser)
			superadmin.GET("/wilayah", superAdminController.GetAllWilayah)
			superadmin.POST("/wilayah", superAdminController.CreateWilayah)
			superadmin.GET("/wilayah/:id", superAdminController.ShowWilayah)
			superadmin.PUT("/wilayah/:id", superAdminController.UpdateWilayah)
			superadmin.DELETE("/wilayah/:id", superAdminController.DeleteWilayah)
			superadmin.DELETE("/laporan/:id", superAdminController.DeleteLaporanSpam)
		}
		api.GET("/notifikasi", controllers.GetNotifikasiUser)
		api.PUT("/notifikasi/read-all", controllers.MarkAllNotifikasiRead)
		api.PATCH("/notifikasi/read-all", controllers.MarkAllNotifikasiRead)
		api.PUT("/notifikasi/:id/read", controllers.MarkNotifikasiRead)
		api.PATCH("/notifikasi/:id/read", controllers.MarkNotifikasiRead)
		api.DELETE("/notifikasi/:id", controllers.DeleteNotifikasi)

		// Self Profile Endpoints
		api.GET("/profile", controllers.GetProfile)
		api.PUT("/profile", controllers.UpdateProfile)
		api.DELETE("/profile", controllers.DeleteAccount)
		api.PUT("/profile/password", controllers.ChangePassword)
		api.PUT("/profile/avatar", controllers.UploadAvatar)
		api.DELETE("/profile/avatar", controllers.DeleteAvatar)
		api.PUT("/profile/photo", controllers.UpdateProfilePhoto)

		// Settings & System Info Endpoints
		api.GET("/settings", controllers.GetSettings)
		api.PUT("/settings", controllers.UpdateSettings)
		api.POST("/settings/logout-all", controllers.LogoutAll)
		api.POST("/auth/logout-all", controllers.LogoutAll)
		api.GET("/system/info", controllers.GetSystemInfo)
	}
}
