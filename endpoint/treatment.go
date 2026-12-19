package endpoint

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ariebrainware/basis-data-ltt/middleware"
	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/util"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// treatmentUserError represents a user-facing (HTTP 400) error in treatment operations.
type treatmentUserError struct {
	msg string
}

func (e *treatmentUserError) Error() string { return e.msg }

// treatmentQueryParams encapsulates all query parameters for treatment listing
type treatmentQueryParams struct {
	limit       int
	offset      int
	therapistID int
	keyword     string
	groupByDate string
	jakartaLoc  *time.Location
}

func validateTreatmentID(c *gin.Context) (string, bool) {
	id := c.Param("id")
	if id == "" {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Missing treatment ID",
			Err: fmt.Errorf("treatment ID is required"),
		})
		return "", false
	}
	return id, true
}

func findTreatmentOrAbort(c *gin.Context, db *gorm.DB, treatmentID string) (*model.Treatment, bool) {
	var treatment model.Treatment
	if err := db.First(&treatment, treatmentID).Error; err != nil {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Treatment not found",
			Err: err,
		})
		return nil, false
	}
	return &treatment, true
}

// applyCreatedAtFilterForTreatments applies a created_at filter for supported ranges on treatment_date.
// Supported values: "last_2_days", "last_3_months", "last_6_months".
func applyCreatedAtFilterForTreatments(query *gorm.DB, groupByDate string) *gorm.DB {
	switch groupByDate {
	case "last_2_days":
		query = query.Where("treatments.treatment_date >= ?", time.Now().AddDate(0, 0, -2))
	case "last_3_months":
		query = query.Where("treatments.treatment_date >= ?", time.Now().AddDate(0, -3, 0))
	case "last_6_months":
		query = query.Where("treatments.treatment_date >= ?", time.Now().AddDate(0, -6, 0))
	}
	return query
}

func getTherapistIDFromSession(db *gorm.DB, sessionToken string) (uint, error) {
	if sessionToken == "" {
		return 0, fmt.Errorf("session token is empty")
	}

	var therapistID uint

	// Single query to join sessions, users, and therapists and fetch therapist ID
	// Includes validation: session not expired, not soft-deleted, and user has therapist role (role_id = 3)
	err := db.Table("sessions").
		Select("therapists.id").
		Joins("JOIN users ON users.id = sessions.user_id").
		Joins("JOIN therapists ON therapists.email = users.email").
		Where("sessions.session_token = ? AND sessions.expires_at > ? AND sessions.deleted_at IS NULL AND users.role_id = 3", sessionToken, time.Now()).
		Scan(&therapistID).Error
	if err != nil {
		return 0, fmt.Errorf("failed to resolve therapist from session: %w", err)
	}
	if therapistID == 0 {
		return 0, fmt.Errorf("therapist not found for session")
	}

	return therapistID, nil
}

func buildTreatmentBaseQuery(db *gorm.DB) *gorm.DB {
	return db.Table("treatments").
		Joins("LEFT JOIN therapists ON therapists.id = treatments.therapist_id AND therapists.deleted_at IS NULL").
		Joins("LEFT JOIN patients ON patients.patient_code = treatments.patient_code AND patients.deleted_at IS NULL").
		Select(`treatments.*,
			therapists.full_name as therapist_name,
			COALESCE(therapists.night_shift, false) as therapist_night_shift,
			patients.full_name as patient_name,
			patients.gender as gender,
			patients.age as age,
			patients.health_history as health_history,
			patients.surgery_history as surgery_history,
			patients.attachment_path as attachment_path,
			COALESCE((SELECT p.price FROM pricings p WHERE p.therapist_id = treatments.therapist_id AND p.deleted_at IS NULL ORDER BY p.id DESC LIMIT 1), 0) as price`).
		Where("treatments.deleted_at IS NULL AND patients.deleted_at IS NULL")
}

func buildCountQuery(db *gorm.DB, keyword string) *gorm.DB {
	query := db.Table("treatments")
	if keyword != "" {
		query = query.Joins("LEFT JOIN patients ON patients.patient_code = treatments.patient_code AND patients.deleted_at IS NULL")
	}
	return query.Where("treatments.deleted_at IS NULL")
}

func applyPagination(query *gorm.DB, limit, offset int) *gorm.DB {
	if limit > 0 {
		query = query.Limit(limit)
	}
	if offset > 0 {
		query = query.Offset(offset)
	}
	return query
}

func applyKeywordFilter(query *gorm.DB, keyword string) *gorm.DB {
	if keyword != "" {
		kw := "%" + keyword + "%"
		return query.Order("treatments.treatment_date DESC").Where("patients.full_name LIKE ? OR treatments.patient_code = ?", kw, keyword)
	}
	return query.Order("treatments.created_at DESC")
}

func applyTherapistFilter(query *gorm.DB, therapistID int) *gorm.DB {
	if therapistID != 0 {
		return query.Where("treatments.therapist_id = ?", therapistID)
	}
	return query
}

func applyDateFilter(query *gorm.DB, groupByDate string, jakartaLoc *time.Location) *gorm.DB {
	if groupByDate == "" {
		return query
	}

	// Try parsing as explicit date first
	if start, err := time.ParseInLocation("2006-01-02", groupByDate, jakartaLoc); err == nil {
		startStr := start.Format("2006-01-02")
		endStr := start.AddDate(0, 0, 1).Format("2006-01-02")
		return query.Where("treatments.treatment_date >= ? AND treatments.treatment_date < ?", startStr, endStr)
	}

	// Otherwise check predefined ranges
	validDates := map[string]bool{
		"last_2_days":   true,
		"last_3_months": true,
		"last_6_months": true,
	}
	if validDates[groupByDate] {
		return applyCreatedAtFilterForTreatments(query, groupByDate)
	}
	return query
}

func fetchTreatments(db *gorm.DB, params treatmentQueryParams) ([]model.ListTreatementResponse, int64, error) {
	var treatments []model.ListTreatementResponse
	var totalTreatments int64

	// Build and execute main query
	query := buildTreatmentBaseQuery(db)
	query = applyPagination(query, params.limit, params.offset)
	query = applyKeywordFilter(query, params.keyword)
	query = applyTherapistFilter(query, params.therapistID)
	query = applyDateFilter(query, params.groupByDate, params.jakartaLoc)

	if err := query.Find(&treatments).Error; err != nil {
		return nil, 0, err
	}
	for i := range treatments {
		treatments[i].ApplyNightSession()
	}

	// Build and execute count query (same filters, no pagination)
	countQuery := buildCountQuery(db, params.keyword)
	countQuery = applyKeywordFilter(countQuery, params.keyword)
	countQuery = applyTherapistFilter(countQuery, params.therapistID)
	countQuery = applyDateFilter(countQuery, params.groupByDate, params.jakartaLoc)

	if err := countQuery.Count(&totalTreatments).Error; err != nil {
		return nil, 0, err
	}

	return treatments, totalTreatments, nil
}

func parseQueryInt(c *gin.Context, key string, defaultVal int) int {
	if s := c.Query(key); s != "" {
		if v, err := strconv.Atoi(s); err == nil && v >= 0 {
			return v
		}
	}
	return defaultVal
}

func resolveTherapistIDFromSession(c *gin.Context, db *gorm.DB) (int, error) {
	userID, ok := middleware.GetUserID(c)
	if !ok {
		return 0, fmt.Errorf("session not found")
	}
	therapistID, err := therapistIDForUser(db, userID)
	if err != nil {
		return 0, err
	}

	maxUint := ^uint(0) >> 1
	if therapistID > maxUint {
		return 0, fmt.Errorf("therapist id overflow: %d", therapistID)
	}
	return int(therapistID), nil
}

func handleSessionError(c *gin.Context, err error) {
	switch {
	case strings.Contains(err.Error(), "session token is empty"):
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Session token is missing in 'session-token' header",
			Err: err,
		})
	case strings.Contains(err.Error(), "session not found"):
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Session not found or has expired",
			Err: err,
		})
	case strings.Contains(err.Error(), "user not found"):
		util.CallUserError(c, util.APIErrorParams{
			Msg: "User associated with the session was not found",
			Err: err,
		})
	case strings.Contains(err.Error(), "therapist not found"):
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Therapist associated with the user was not found",
			Err: err,
		})
	default:
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to get therapist ID from session",
			Err: err,
		})
	}
}

// ListTreatments godoc
// @Summary      List all treatments
// @Description  Get a paginated list of treatments with optional filtering by therapist, keyword, and date
// @Tags         Treatment
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        limit query int false "Limit number of results"
// @Param        offset query int false "Offset for pagination"
// @Param        therapist_id query int false "Filter by therapist ID"
// @Param        keyword query string false "Search keyword for patient name or patient code"
// @Param        group_by_date query string false "Filter by specific date (YYYY-MM-DD format)"
// @Param        filter_by_therapist query boolean false "Filter by logged-in therapist"
// @Success      200 {object} util.APIResponse{data=object} "Treatments fetched successfully"
// @Failure      400 {object} util.APIResponse "Invalid request or session error"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /treatment [get]
func ListTreatments(c *gin.Context) {
	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}

	jakartaLoc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to load timezone",
			Err: err,
		})
		return
	}

	params := treatmentQueryParams{
		limit:       parseQueryInt(c, "limit", 0),
		offset:      parseQueryInt(c, "offset", 0),
		therapistID: parseQueryInt(c, "therapist_id", 0),
		keyword:     c.Query("keyword"),
		groupByDate: c.Query("group_by_date"),
		jakartaLoc:  jakartaLoc,
	}

	if c.Query("filter_by_therapist") == "true" {
		therapistID, err := resolveTherapistIDFromSession(c, db)
		if err != nil {
			handleSessionError(c, err)
			return
		}
		params.therapistID = therapistID
	}

	treatments, totalTreatments, err := fetchTreatments(db, params)
	if err != nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to fetch treatments",
			Err: err,
		})
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg:  "Treatments fetched successfully",
		Data: map[string]interface{}{"total": totalTreatments, "total_fetched": len(treatments), "treatments": treatments},
	})
}

// lockPatientForTreatment locks the patient's row for the rest of the
// transaction, so that two requests creating a treatment for the same patient
// (a double click, a retried request) run one after the other instead of both
// passing the duplicate check before either has inserted. Several patients may
// share one code, so it always locks the oldest live one.
func lockPatientForTreatment(tx *gorm.DB, patientCode string) error {
	var patient model.Patient
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("patient_code = ? AND deleted_at IS NULL", patientCode).
		Order("id ASC").
		First(&patient).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &treatmentUserError{msg: "Patient not found"}
	}
	return err
}

// ensureNoDuplicateTreatment fails when the patient already has a live
// treatment at this date and time. excludeID skips the treatment being edited.
// It is a locking read so it sees rows other transactions have just committed.
func ensureNoDuplicateTreatment(tx *gorm.DB, date, patientCode string, excludeID uint) error {
	query := tx.Model(&model.Treatment{}).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("treatment_date = ? AND patient_code = ?", date, patientCode)
	if excludeID != 0 {
		query = query.Where("id <> ?", excludeID)
	}
	var existing model.Treatment
	err := query.First(&existing).Error
	if err == nil {
		return &treatmentUserError{msg: duplicateTreatmentMsg}
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	return err
}

const duplicateTreatmentMsg = "Treatment with this date already exists for this patient"

func createTreatmentAndTransaction(c *gin.Context, db *gorm.DB, req model.TreatementRequest) (*model.Treatment, error) {
	var treatment model.Treatment
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := lockPatientForTreatment(tx, req.PatientCode); err != nil {
			return err
		}
		if err := ensureNoDuplicateTreatment(tx, req.TreatmentDate, req.PatientCode, 0); err != nil {
			return err
		}

		therapistID, err := resolveTherapistID(c, tx, req)
		if err != nil {
			return &treatmentUserError{msg: err.Error()}
		}

		if err := ensureTherapistRegistered(tx, therapistID); err != nil {
			return &treatmentUserError{msg: err.Error()}
		}

		var pricing model.Pricing
		if err := tx.Model(&model.Pricing{}).Where("therapist_id = ?", therapistID).Order("id DESC").First(&pricing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return &treatmentUserError{msg: "pricing not found for therapist"}
			}
			return err
		}

		treatment = model.Treatment{
			TreatmentDate: req.TreatmentDate,
			PatientCode:   req.PatientCode,
			TherapistID:   therapistID,
			Issues:        req.Issues,
			Treatment:     strings.Join(req.Treatment, ","),
			Remarks:       req.Remarks,
			NextVisit:     req.NextVisit,
		}
		if err := tx.Create(&treatment).Error; err != nil {
			return err
		}

		paymentStatus := req.Transaction.PaymentStatus
		if paymentStatus == "" {
			paymentStatus = "unpaid"
		}

		if !isValidTransactionPaymentStatus(paymentStatus) {
			return &treatmentUserError{msg: "payment_status must be 'paid', 'partial', or 'unpaid'"}
		}

		transaction := model.Transaction{
			TreatmentID:   treatment.ID,
			TherapistID:   therapistID,
			Amount:        pricing.Price,
			Remarks:       req.Transaction.Remarks,
			PaymentMethod: req.Transaction.PaymentMethod,
			PaymentStatus: paymentStatus,
		}
		if err := tx.Create(&transaction).Error; err != nil {
			return err
		}

		return nil
	})
	if err != nil {
		return nil, err
	}
	return &treatment, nil
}

// CreateTreatment godoc
// @Summary      Create a new treatment
// @Description  Add a new treatment record
// @Tags         Treatment
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        request body model.TreatementRequest true "Treatment information"
// @Success      200 {object} util.APIResponse "Treatment created successfully"
// @Failure      400 {object} util.APIResponse "Invalid request or duplicate treatment"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /treatment [post]
func CreateTreatment(c *gin.Context) {
	var req model.TreatementRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Invalid input data",
			Err: err,
		})
		return
	}

	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}

	// The patient lookup and the duplicate check run inside the transaction,
	// under a lock on the patient row; see lockPatientForTreatment.
	treatment, err := createTreatmentAndTransaction(c, db, req)
	if err != nil {
		var ue *treatmentUserError
		if errors.As(err, &ue) {
			util.CallUserError(c, util.APIErrorParams{
				Msg: ue.msg,
				Err: err,
			})
		} else {
			util.CallServerError(c, util.APIErrorParams{
				Msg: "Failed to create treatment",
				Err: err,
			})
		}
		return
	}

	notifyTreatmentCreated(db, treatment)

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg:  "Treatment created successfully",
		Data: nil,
	})
}

// updateTreatmentRecord applies updates to a treatment. When the date or the
// patient changes it first checks, under the same lock CreateTreatment takes,
// that the patient has no other treatment at that date and time.
func updateTreatmentRecord(db *gorm.DB, existing *model.Treatment, updates model.Treatment) error {
	date, patientCode := existing.TreatmentDate, existing.PatientCode
	if updates.TreatmentDate != "" {
		date = updates.TreatmentDate
	}
	if updates.PatientCode != "" {
		patientCode = updates.PatientCode
	}
	if date == existing.TreatmentDate && patientCode == existing.PatientCode {
		return db.Model(existing).Updates(updates).Error
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := lockPatientForTreatment(tx, patientCode); err != nil {
			return err
		}
		if err := ensureNoDuplicateTreatment(tx, date, patientCode, existing.ID); err != nil {
			return err
		}
		return tx.Model(existing).Updates(updates).Error
	})
}

// UpdateTreatment godoc
// @Summary      Update treatment information
// @Description  Update an existing treatment record
// @Tags         Treatment
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path string true "Treatment ID"
// @Param        request body model.Treatment true "Updated treatment information"
// @Success      200 {object} util.APIResponse{data=model.Treatment} "Treatment updated successfully"
// @Failure      400 {object} util.APIResponse "Invalid request or treatment not found"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /treatment/{id} [patch]
func UpdateTreatment(c *gin.Context) {
	treatmentID, ok := validateTreatmentID(c)
	if !ok {
		return
	}

	type updateTreatmentRequest struct {
		model.Treatment
		HealthHistory  *string     `json:"health_history,omitempty"`
		SurgeryHistory *string     `json:"surgery_history,omitempty"`
		AttachmentPath interface{} `json:"attachment_path,omitempty"`
	}

	var req updateTreatmentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Invalid input data",
			Err: err,
		})
		return
	}

	updates := req.Treatment

	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}

	existingTreatment, ok := findTreatmentOrAbort(c, db, treatmentID)
	if !ok {
		return
	}

	roleIDVal, exists := c.Get("role_id")
	if exists {
		if roleID, ok := roleIDVal.(uint32); ok && roleID == model.RoleTherapist {
			therapistID, err := resolveTherapistIDFromSession(c, db)
			if err != nil {
				handleSessionError(c, err)
				return
			}
			if existingTreatment.TherapistID != uint(therapistID) {
				util.CallUserNotAuthorized(c, util.APIErrorParams{
					Msg: "You can only edit treatments assigned to you",
					Err: fmt.Errorf("therapist ID mismatch: treatment has therapist %d, but session has therapist %d", existingTreatment.TherapistID, therapistID),
				})
				return
			}
			if updates.TherapistID != 0 && updates.TherapistID != uint(therapistID) {
				util.CallUserForbidden(c, util.APIErrorParams{
					Msg: "You cannot change the therapist assigned to this treatment",
					Err: fmt.Errorf("therapist cannot reassign treatment to therapist %d", updates.TherapistID),
				})
				return
			}
			// Patient access is derived from a therapist's treatments, so moving
			// one to another patient would grant access to that patient.
			if updates.PatientCode != "" && updates.PatientCode != existingTreatment.PatientCode {
				util.CallUserForbidden(c, util.APIErrorParams{
					Msg: "You cannot move this treatment to another patient",
					Err: fmt.Errorf("therapist cannot change patient_code from %s to %s", existingTreatment.PatientCode, updates.PatientCode),
				})
				return
			}
		}
	}

	if err := updateTreatmentRecord(db, existingTreatment, updates); err != nil {
		var ue *treatmentUserError
		if errors.As(err, &ue) {
			util.CallUserError(c, util.APIErrorParams{Msg: ue.msg, Err: err})
			return
		}
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to update treatment",
			Err: err,
		})
		return
	}

	if req.HealthHistory != nil || req.SurgeryHistory != nil || req.AttachmentPath != nil {
		var patient model.Patient
		if err := db.Where("patient_code = ? AND deleted_at IS NULL", existingTreatment.PatientCode).First(&patient).Error; err == nil {
			patientUpdates := map[string]interface{}{}
			if req.HealthHistory != nil {
				patientUpdates["health_history"] = *req.HealthHistory
			}
			if req.SurgeryHistory != nil {
				patientUpdates["surgery_history"] = *req.SurgeryHistory
			}
			if req.AttachmentPath != nil {
				switch v := req.AttachmentPath.(type) {
				case string:
					patientUpdates["attachment_path"] = v
				case []interface{}:
					var strArr []string
					for _, item := range v {
						if s, ok := item.(string); ok && s != "" {
							strArr = append(strArr, s)
						}
					}
					patientUpdates["attachment_path"] = strings.Join(strArr, ",")
				case []string:
					patientUpdates["attachment_path"] = strings.Join(v, ",")
				}
			}
			if len(patientUpdates) > 0 {
				db.Model(&patient).Updates(patientUpdates)
			}
		}
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg:  "Treatment updated successfully",
		Data: existingTreatment,
	})
}

// DeleteTreatment godoc
// @Summary      Delete a treatment
// @Description  Soft delete a treatment record by ID
// @Tags         Treatment
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path string true "Treatment ID"
// @Success      200 {object} util.APIResponse "Treatment deleted successfully"
// @Failure      400 {object} util.APIResponse "Treatment not found"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /treatment/{id} [delete]
func DeleteTreatment(c *gin.Context) {
	treatmentID, ok := validateTreatmentID(c)
	if !ok {
		return
	}

	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}

	existingTreatment, ok := findTreatmentOrAbort(c, db, treatmentID)
	if !ok {
		return
	}

	if err := db.Delete(existingTreatment).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to delete treatment",
			Err: err,
		})
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg:  "Treatment deleted successfully",
		Data: nil,
	})
}
