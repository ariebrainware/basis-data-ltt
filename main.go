// main.go
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "time/tzdata"

	"github.com/ariebrainware/basis-data-ltt/config"
	_ "github.com/ariebrainware/basis-data-ltt/docs"
	"github.com/ariebrainware/basis-data-ltt/endpoint"
	"github.com/ariebrainware/basis-data-ltt/middleware"
	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/notification"
	"github.com/ariebrainware/basis-data-ltt/queue"
	"github.com/ariebrainware/basis-data-ltt/util"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"gorm.io/gorm"
)

// @title           LTT Backend API
// @version         v1.7.2
// @description     REST API for managing patient data, treatments, and therapy sessions
// @description     This API provides endpoints for patient management, disease tracking, treatment records, and therapist management.

// @contact.name   Arie Brainware
// @contact.email  support@ariebrainware.com

// @license.name  MIT
// @license.url   https://opensource.org/licenses/MIT

// @host      localhost:19091
// @BasePath  /

// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Type "Bearer" followed by a space and JWT token.

// @securityDefinitions.apikey SessionToken
// @in header
// @name session-token
// @description Session token for authenticated requests

func main() {
	// Keep main small: delegate work to helper functions
	cfg := config.LoadConfig()

	if err := initJWT(cfg); err != nil {
		log.Fatalf("JWT init failed: %v", err)
	}

	if err := setTimezone(); err != nil {
		log.Fatalf("Timezone init failed: %v", err)
	}

	db, err := initDB()
	if err != nil {
		log.Fatalf("Error connecting to DB: %v", err)
	}

	util.SetSecurityLoggerDB(db)

	// Initialize optional services (GeoIP, user email cache, Redis)
	initServices()
	defer util.CloseGeoIP()

	if err := migrateAndSeed(db); err != nil {
		log.Fatalf("Migration/seed failed: %v", err)
	}

	r := setupRouter(cfg, db)

	srv := createServer(cfg, r)

	go startServer(srv)

	waitForShutdown(srv, cfg, db)
}

func initJWT(cfg *config.Config) error {
	util.InitJWTSecretFromEnv()
	if cfg.AppEnv != "test" {
		return util.ValidateJWTSecret()
	}
	return nil
}

func setTimezone() error {
	location, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		return err
	}
	time.Local = location
	return nil
}

func initDB() (*gorm.DB, error) {
	return config.ConnectMySQL()
}

func migrateAndSeed(db *gorm.DB) error {
	applyDiseaseCodenameMigrationFix(db)

	// Tag the default night-shift therapists only when the column is first added,
	// so later changes made by admins are not overridden on restart.
	addingNightShift := db.Migrator().HasTable(&model.Therapist{}) && !db.Migrator().HasColumn(&model.Therapist{}, "night_shift")

	if err := db.AutoMigrate(&model.Patient{}, &model.Disease{}, &model.User{}, &model.Session{}, &model.Therapist{}, &model.Role{}, &model.Treatment{}, &model.Pricing{}, &model.Transaction{}, &model.PatientCode{}, &model.SecurityLog{}, &model.Item{}, &model.Employee{}, &model.EmployeeAttachment{}, &model.Expense{}, &model.Attendance{}, &model.Leave{}); err != nil {
		return err
	}

	if addingNightShift {
		if err := model.TagDefaultNightShiftTherapists(db); err != nil {
			log.Printf("Warning: failed to tag night-shift therapists: %v", err)
		}
	}

	runLegacyMigrations(db)

	return model.SeedRoles(db)
}

func applyDiseaseCodenameMigrationFix(db *gorm.DB) {
	// Pre-migration fix for diseases.codename to avoid unique-index failures.
	if !db.Migrator().HasTable(&model.Disease{}) {
		return
	}

	if err := db.Exec("ALTER TABLE diseases MODIFY codename varchar(191) NULL").Error; err != nil {
		log.Printf("Warning: failed to alter diseases.codename to NULL-able: %v", err)
	} else {
		log.Println("Converted diseases.codename to allow NULLs (if applicable)")
	}

	if err := db.Exec("UPDATE diseases SET codename = NULL WHERE codename = ''").Error; err != nil {
		log.Printf("Warning: failed to nullify empty codename values: %v", err)
	} else {
		log.Println("Nullified empty codename values in diseases table (if any)")
	}
}

func runLegacyMigrations(db *gorm.DB) {
	// Legacy column drops: only run when RUN_LEGACY_MIGRATIONS=true to avoid
	// table locks or unintended schema changes on every startup.
	if os.Getenv("RUN_LEGACY_MIGRATIONS") != "true" {
		return
	}

	dropLegacyColumn(db, &model.Pricing{}, "treatment_id", "pricings.treatment_id")
	dropLegacyColumn(db, &model.Transaction{}, "additional_charge", "transactions.additional_charge")
}

func dropLegacyColumn(db *gorm.DB, model interface{}, columnName, label string) {
	if !db.Migrator().HasColumn(model, columnName) {
		return
	}

	if err := db.Migrator().DropColumn(model, columnName); err != nil {
		log.Printf("Warning: failed to drop %s: %v", label, err)
		return
	}

	log.Printf("Dropped legacy %s column", label)
}

func setupRouter(cfg *config.Config, db *gorm.DB) *gin.Engine {
	gin.SetMode(cfg.GinMode)
	r := gin.Default()
	// By default gin trusts X-Forwarded-For from any peer, which lets a client
	// pick its own IP and step around the per-IP login rate limit. Only trust
	// the proxies listed in TRUSTED_PROXIES (comma separated IPs or CIDRs).
	if err := r.SetTrustedProxies(trustedProxiesFromEnv()); err != nil {
		log.Fatalf("Invalid TRUSTED_PROXIES: %v", err)
	}
	r.Use(middleware.SecurityHeaders())
	r.Use(middleware.CORSMiddleware())
	r.Use(middleware.DatabaseMiddleware(db))
	r.Use(middleware.EndpointCallLogger())

	registerPublicRoutes(r, cfg)
	registerAuthenticatedRoutes(r, cfg)

	return r
}

func registerPublicRoutes(r *gin.Engine, cfg *config.Config) {
	r.GET("/", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": fmt.Sprintf("Welcome to %s!", cfg.AppName)})
	})

	// Swagger exposes the full API map, so it is opt-in: never served in
	// production unless ENABLE_SWAGGER=true is set explicitly.
	if isSwaggerEnabled(cfg.AppEnv) {
		r.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
	}
	// Patient self-registration is public, so cap its body size and rate.
	publicRateLimit := middleware.RateLimiter(middleware.RateLimitConfig{Limit: 60, Window: 15 * time.Minute})
	r.POST("/patient", publicRateLimit, middleware.MaxBodySize(5<<20), endpoint.CreatePatient)
	r.POST("/patient/upload", publicRateLimit, endpoint.UploadAttachment)

	authRateLimit := middleware.RateLimiter(middleware.RateLimitConfig{Limit: 5, Window: 15 * time.Minute})
	r.POST("/login", authRateLimit, endpoint.Login)
	// Public signup is closed: only an Admin can create accounts (POST /user).
	r.GET("/token/validate", endpoint.ValidateToken)
}

// trustedProxiesFromEnv returns the proxies listed in TRUSTED_PROXIES, or nil
// (trust none, use the TCP peer address) when it is unset.
func trustedProxiesFromEnv() []string {
	var proxies []string
	for _, p := range strings.Split(os.Getenv("TRUSTED_PROXIES"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			proxies = append(proxies, p)
		}
	}
	return proxies
}

func registerAuthenticatedRoutes(r *gin.Engine, cfg *config.Config) {
	auth := r.Group("/")
	auth.Use(middleware.ValidateLoginToken())

	auth.DELETE("/logout", endpoint.Logout)
	auth.PATCH("/user", endpoint.UpdateUser)
	auth.POST("/verify-password", endpoint.VerifyPassword)

	// Attachment download routes (Strict authentication required via session-token header, cookie, or ?token= query param)
	// Patient/treatment attachments belong to the front desk; transaction
	// receipts to the front desk (who takes payment) and the back office.
	clinicalFiles := middleware.RequireRole(model.RoleAdmin, model.RoleTherapist, model.RoleFrontDesk)
	financeFiles := middleware.RequireRole(model.RoleAdmin, model.RoleFrontDesk, model.RoleBackOffice)
	sharedFiles := middleware.RequireRole(model.RoleAdmin, model.RoleTherapist, model.RoleFrontDesk, model.RoleBackOffice)
	auth.GET("/storage/attachments/:filename", sharedFiles, endpoint.DownloadTransactionAttachment)
	auth.GET("/uploads/attachments/:filename", sharedFiles, endpoint.DownloadTransactionAttachment)
	auth.GET("/transaction/attachment/:filename", financeFiles, endpoint.DownloadTransactionAttachment)
	auth.GET("/attachments/:filename", sharedFiles, endpoint.DownloadTransactionAttachment)
	auth.GET("/patient/attachment/:filename", clinicalFiles, endpoint.DownloadTransactionAttachment)
	auth.GET("/treatment/attachment/:filename", clinicalFiles, endpoint.DownloadTransactionAttachment)
	// Patient signatures (personal data) require a staff session.
	auth.GET("/uploads/signatures/:filename", sharedFiles, endpoint.DownloadSignature)

	registerUserRoutes(auth)
	registerPatientRoutes(auth)
	registerTreatmentRoutes(auth)
	registerDiseaseRoutes(auth)
	registerPricingRoutes(auth)
	registerItemRoutes(auth)
	registerTransactionRoutes(auth)
	registerTherapistRoutes(auth)
	registerEmployeeRoutes(auth)
	registerExpenseRoutes(auth)
	registerHRRoutes(auth)
	registerNotificationRoutes(auth)

	if cfg.AppEnv != "production" {
		auth.GET("/debug/dbinfo", middleware.RequireRole(model.RoleAdmin), endpoint.DebugDBInfo)
	}
}

// Role-based access (issue #333):
//   - Admin: master account, full access to everything.
//   - Front Desk: registers patients, creates treatment sessions and
//     records payments (view and update transactions, read items).
//   - Back Office: finance and operations (pricing, stock, transactions,
//     expenses, HR); read-only access to patients, treatments and therapists
//     for reports and invoices.
//   - Therapist: reads every patient and treatment, so they can follow a
//     patient's full history across therapists (issue #338); edits only their
//     own treatments and the patients they have treated.
// Deleting patients, treatments, therapists and diseases stays Admin-only.

func registerUserRoutes(auth *gin.RouterGroup) {
	userAdmin := auth.Group("/user")
	userAdmin.Use(middleware.RequireRole(model.RoleAdmin))
	userAdmin.GET("", endpoint.ListUsers)
	userAdmin.POST("", endpoint.CreateUser)
	userAdmin.DELETE("/:id", endpoint.DeleteUser)
	userAdmin.PATCH("/:id/role", endpoint.UpdateUserRole)
	userAdmin.PATCH("/:id/status", endpoint.UpdateUserStatus)
	userAdmin.POST("/:id/reset-password", endpoint.ResetUserPassword)

	auth.GET("/user/:id", middleware.RequireRoleOrOwner(model.RoleAdmin), endpoint.GetUserInfo)
	auth.PATCH("/user/:id", middleware.RequireRole(model.RoleAdmin), endpoint.UpdateUserByID)
}

func registerPatientRoutes(auth *gin.RouterGroup) {
	patient := auth.Group("/patient")
	patient.GET("", middleware.RequireRole(model.RoleAdmin, model.RoleTherapist, model.RoleFrontDesk, model.RoleBackOffice), endpoint.ListPatients)
	patient.GET("/:id", middleware.RequireRole(model.RoleAdmin, model.RoleTherapist, model.RoleFrontDesk, model.RoleBackOffice), endpoint.GetPatientInfo)
	patient.PATCH("/:id", middleware.RequireRole(model.RoleAdmin, model.RoleTherapist, model.RoleFrontDesk), middleware.MaxBodySize(5<<20), endpoint.UpdatePatient)
	patient.DELETE("/:id", middleware.RequireRole(model.RoleAdmin), endpoint.DeletePatient)
}

func registerTreatmentRoutes(auth *gin.RouterGroup) {
	treatment := auth.Group("/treatment")
	treatment.GET("", middleware.RequireRole(model.RoleAdmin, model.RoleTherapist, model.RoleUser, model.RoleFrontDesk, model.RoleBackOffice), endpoint.ListTreatments)
	treatment.POST("", middleware.RequireRole(model.RoleAdmin, model.RoleFrontDesk), endpoint.CreateTreatment)
	treatment.POST("/upload", middleware.RequireRole(model.RoleAdmin, model.RoleTherapist, model.RoleFrontDesk), endpoint.UploadAttachment)
	treatment.PATCH("/:id", middleware.RequireRole(model.RoleAdmin, model.RoleTherapist, model.RoleFrontDesk), endpoint.UpdateTreatment)
	treatment.DELETE("/:id", middleware.RequireRole(model.RoleAdmin), endpoint.DeleteTreatment)
}

func registerDiseaseRoutes(auth *gin.RouterGroup) {
	disease := auth.Group("/disease")
	disease.GET("", middleware.RequireRole(model.RoleAdmin, model.RoleTherapist, model.RoleFrontDesk), endpoint.ListDiseases)
	disease.POST("", middleware.RequireRole(model.RoleAdmin), endpoint.CreateDisease)
	disease.GET("/:id", middleware.RequireRole(model.RoleAdmin), endpoint.GetDiseaseInfo)
	disease.PATCH("/:id", middleware.RequireRole(model.RoleAdmin), endpoint.UpdateDisease)
	disease.DELETE("/:id", middleware.RequireRole(model.RoleAdmin), endpoint.DeleteDisease)
}

func registerPricingRoutes(auth *gin.RouterGroup) {
	pricing := auth.Group("/pricing")
	pricing.Use(middleware.RequireRole(model.RoleAdmin, model.RoleBackOffice))
	pricing.GET("", endpoint.ListPricings)
	pricing.POST("", endpoint.CreatePricing)
	pricing.GET("/:id", endpoint.GetPricingInfo)
	pricing.PATCH("/:id", endpoint.UpdatePricing)
	pricing.DELETE("/:id", endpoint.DeletePricing)
}

func registerItemRoutes(auth *gin.RouterGroup) {
	item := auth.Group("/item")
	// Front Desk reads items to add them to transactions and invoices; stock
	// management stays with Admin and Back Office.
	readItems := middleware.RequireRole(model.RoleAdmin, model.RoleFrontDesk, model.RoleBackOffice)
	manageItems := middleware.RequireRole(model.RoleAdmin, model.RoleBackOffice)
	item.GET("", readItems, endpoint.ListItems)
	item.POST("", manageItems, endpoint.CreateItem)
	item.GET("/:id", readItems, endpoint.GetItemInfo)
	item.PATCH("/:id", manageItems, endpoint.UpdateItem)
	item.DELETE("/:id", manageItems, endpoint.DeleteItem)
}

func registerTransactionRoutes(auth *gin.RouterGroup) {
	transaction := auth.Group("/transaction")
	transaction.Use(middleware.RequireRole(model.RoleAdmin, model.RoleFrontDesk, model.RoleBackOffice))
	transaction.GET("", endpoint.ListTransactions)
	transaction.GET("/:id", endpoint.GetTransactionInfo)
	transaction.PATCH("/:id", endpoint.UpdateTransaction)
	transaction.POST("/upload", endpoint.UploadTransactionAttachment)
}

func registerTherapistRoutes(auth *gin.RouterGroup) {
	therapist := auth.Group("/therapist")
	therapist.GET("", middleware.RequireRole(model.RoleAdmin, model.RoleTherapist, model.RoleFrontDesk, model.RoleBackOffice), endpoint.ListTherapist)
	therapist.GET("/:id", middleware.RequireRole(model.RoleAdmin, model.RoleTherapist, model.RoleFrontDesk, model.RoleBackOffice), endpoint.GetTherapistInfo)
	therapist.POST("", middleware.RequireRole(model.RoleAdmin), endpoint.CreateTherapist)
	therapist.PATCH("/:id", middleware.RequireRole(model.RoleAdmin), endpoint.UpdateTherapist)
	therapist.DELETE("/:id", middleware.RequireRole(model.RoleAdmin), endpoint.DeleteTherapist)
	therapist.PUT("/:id", middleware.RequireRole(model.RoleAdmin), endpoint.TherapistApproval)
}

func registerEmployeeRoutes(auth *gin.RouterGroup) {
	employee := auth.Group("/employee")
	employee.Use(middleware.RequireRole(model.RoleAdmin, model.RoleBackOffice))
	employee.GET("", endpoint.ListEmployees)
	employee.POST("", endpoint.CreateEmployee)
	employee.GET("/:id", endpoint.GetEmployeeInfo)
	employee.PATCH("/:id", endpoint.UpdateEmployee)
	employee.DELETE("/:id", endpoint.DeleteEmployee)
	employee.GET("/:id/attachment", endpoint.ListEmployeeAttachments)
	employee.POST("/:id/attachment", endpoint.UploadEmployeeAttachment)
	employee.GET("/:id/attachment/:attachmentId", endpoint.DownloadEmployeeAttachment)
	employee.DELETE("/:id/attachment/:attachmentId", endpoint.DeleteEmployeeAttachment)
}

func registerExpenseRoutes(auth *gin.RouterGroup) {
	expense := auth.Group("/expense")
	expense.Use(middleware.RequireRole(model.RoleAdmin, model.RoleBackOffice))
	expense.GET("", endpoint.ListExpenses)
	expense.GET("/summary", endpoint.GetExpenseSummary)
	expense.POST("", endpoint.CreateExpense)
	expense.GET("/:id", endpoint.GetExpenseInfo)
	expense.PATCH("/:id", endpoint.UpdateExpense)
	expense.DELETE("/:id", endpoint.DeleteExpense)
}

func registerHRRoutes(auth *gin.RouterGroup) {
	attendance := auth.Group("/attendance")
	attendance.Use(middleware.RequireRole(model.RoleAdmin, model.RoleBackOffice))
	attendance.GET("", endpoint.ListAttendance)
	attendance.GET("/summary", endpoint.GetAttendanceSummary)
	attendance.POST("/import", endpoint.ImportAttendance)

	leave := auth.Group("/leave")
	leave.Use(middleware.RequireRole(model.RoleAdmin, model.RoleBackOffice))
	leave.GET("", endpoint.ListLeaves)
	leave.GET("/balance", endpoint.GetLeaveBalance)
	leave.POST("", endpoint.CreateLeave)
	leave.PATCH("/:id", endpoint.UpdateLeave)
	leave.DELETE("/:id", endpoint.DeleteLeave)
}

func registerNotificationRoutes(auth *gin.RouterGroup) {
	notifications := auth.Group("/notifications")
	notifications.GET("", endpoint.ListNotifications)
	notifications.GET("/unread-count", endpoint.GetUnreadNotificationCount)
	notifications.PATCH("/read-all", endpoint.MarkAllNotificationsRead)
	notifications.PATCH("/:id/read", endpoint.MarkNotificationRead)
}

func createServer(cfg *config.Config, handler http.Handler) *http.Server {
	address := fmt.Sprintf(":%d", cfg.AppPort)
	return &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func startServer(srv *http.Server) {
	address := srv.Addr
	enabled, cert, key := isTLSEnabled()
	if enabled {
		log.Printf("Starting HTTPS server on %s", address)
		if err := srv.ListenAndServeTLS(cert, key); err != nil && err != http.ErrServerClosed {
			log.Fatalf("error starting HTTPS server: %v", err)
		}
		return
	}

	log.Printf("Starting HTTP server on %s", address)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("error starting HTTP server: %v", err)
	}
}

// isSwaggerEnabled reports whether the Swagger UI should be served. It is on
// by default only for local development and tests; any other APPENV
// (production, staging, or an unset value) needs ENABLE_SWAGGER=true.
func isSwaggerEnabled(appEnv string) bool {
	switch os.Getenv("ENABLE_SWAGGER") {
	case "true":
		return true
	case "false":
		return false
	}
	switch appEnv {
	case "local", "development", "dev", "test":
		return true
	}
	return false
}

// isTLSEnabled returns whether TLS should be used and the cert/key paths
func isTLSEnabled() (bool, string, string) {
	cert := os.Getenv("TLS_CERT_FILE")
	key := os.Getenv("TLS_KEY_FILE")

	enabledEnv := os.Getenv("ENABLE_TLS") == "true"
	if !enabledEnv {
		return false, "", ""
	}

	// Ensure both certificate and key are provided
	if cert == "" || key == "" {
		return false, "", ""
	}

	return true, cert, key
}

// initServices initializes optional runtime services like GeoIP, user cache, and Redis.
func initServices() {
	if err := util.InitGeoIP(os.Getenv("GEOIP_DB_PATH")); err != nil {
		log.Printf("Warning: could not initialize GeoIP DB: %v", err)
	}

	util.InitUserEmailCacheFromEnv()

	if _, err := config.ConnectRedis(); err != nil {
		log.Printf("Warning: could not connect to Redis: %v", err)
	} else {
		log.Println("Redis initialization complete")
	}

	if err := queue.Init(os.Getenv("QUEUE_GRPC_ADDR"), os.Getenv("QUEUE_GRPC_TOKEN")); err != nil {
		log.Printf("Warning: notifications are off: %v", err)
	} else if !queue.Enabled() {
		log.Println("Notifications are off: QUEUE_GRPC_ADDR is not set")
	}

	if err := notification.Init(os.Getenv("NOTIFICATION_GRPC_ADDR"), os.Getenv("NOTIFICATION_GRPC_TOKEN")); err != nil {
		log.Printf("Warning: notification service client is off: %v", err)
	} else if !notification.Enabled() {
		log.Println("Notification service client is off: NOTIFICATION_GRPC_ADDR is not set")
	}
}

func waitForShutdown(srv *http.Server, cfg *config.Config, db *gorm.DB) {
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("Shutdown signal received, shutting down server...")

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.ShutdownTimeout)*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("Server forced to shutdown: %v", err)
	}

	// Publishing takes milliseconds when ltt-queue is up. Do not hold the
	// shutdown for long when it is down.
	queueCtx, queueCancel := context.WithTimeout(ctx, 2*time.Second)
	queue.Close(queueCtx)
	queueCancel()
	notification.Close()

	if sqlDB, err := db.DB(); err == nil {
		if err := sqlDB.Close(); err != nil {
			log.Printf("Error closing database: %v", err)
		}
	} else {
		log.Printf("Failed to get raw DB from GORM: %v", err)
	}

	log.Println("Server exiting")
}
