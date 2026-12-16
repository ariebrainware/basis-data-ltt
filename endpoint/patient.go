package endpoint

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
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

type listQuery struct {
	Limit       int
	Offset      int
	Keyword     string
	GroupByDate string
	SortBy      string
	SortDir     string
}

func parseQueryParams(c *gin.Context) listQuery {
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))
	keyword := c.Query("keyword")
	groupByDate := c.Query("group_by_date")
	sortBy := c.Query("sort")                       // supported values: full_name, patient_code
	sortDir := strings.ToLower(c.Query("sort_dir")) // supported values: asc, desc
	return listQuery{
		Limit:       limit,
		Offset:      offset,
		Keyword:     keyword,
		GroupByDate: groupByDate,
		SortBy:      sortBy,
		SortDir:     sortDir,
	}
}

// applyCreatedAtFilter applies a created_at filter for supported ranges.
// Supported values for groupByDate: "last_2_days", "last_3_months", "last_6_months".
func applyCreatedAtFilter(query *gorm.DB, groupByDate string) *gorm.DB {
	switch groupByDate {
	case "last_2_days":
		query = query.Where("created_at >= ?", time.Now().AddDate(0, 0, -2))
	case "last_3_months":
		query = query.Where("created_at >= ?", time.Now().AddDate(0, -3, 0))
	case "last_6_months":
		query = query.Where("created_at >= ?", time.Now().AddDate(0, -6, 0))
	default:
		// If an unknown non-empty value is provided, log it for debugging.
		if groupByDate != "" {
			fmt.Printf("applyCreatedAtFilter: unknown group_by_date value: %s\n", groupByDate)
		}
	}
	return query
}

// getDBOrAbort retrieves the database connection or aborts with an error response.
// Returns the database connection and true if successful, or nil and false if failed.
func getDBOrAbort(c *gin.Context) (*gorm.DB, bool) {
	db := middleware.GetDB(c)
	if db == nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Database connection not available",
			Err: fmt.Errorf("db is nil"),
		})
		return nil, false
	}
	return db, true
}

func fetchPatients(db *gorm.DB, q listQuery) ([]model.Patient, int64, error) {
	var patients []model.Patient
	var totalPatient int64
	query := db

	// Determine order direction safely (only allow asc/desc)
	orderDir := "ASC"
	if strings.ToLower(q.SortDir) == "desc" {
		orderDir = "DESC"
	}

	// Apply sorting: if front-end requests sorting, use that; otherwise default to created_at DESC
	switch q.SortBy {
	case "full_name":
		query = query.Order(fmt.Sprintf("patients.full_name %s", orderDir))
	case "patient_code":
		query = query.Order(fmt.Sprintf("patients.patient_code %s", orderDir))
	default:
		query = query.Order("patients.created_at DESC")
	}

	if q.Limit > 0 {
		query = query.Limit(q.Limit)
	}
	if q.Offset > 0 {
		query = query.Offset(q.Offset)
	}
	if q.Keyword != "" {
		kw := "%" + q.Keyword + "%"
		query = query.Where("full_name LIKE ? OR patient_code LIKE ? OR address LIKE ? OR phone_number LIKE ?", kw, kw, kw, kw)
	}
	query = applyCreatedAtFilter(query, q.GroupByDate)

	if err := query.Find(&patients).Error; err != nil {
		return nil, 0, err
	}

	db.Model(&model.Patient{}).Count(&totalPatient)
	return patients, totalPatient, nil
}

// ListPatients godoc
// @Summary      List all patients
// @Description  Get a paginated list of patients with optional filtering
// @Tags         Patient
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        limit query int false "Limit number of results"
// @Param        offset query int false "Offset for pagination"
// @Param        keyword query string false "Search keyword for patient name, code, address, or phone"
// @Param        group_by_date query string false "Filter by date range (last_2_days, last_3_months, last_6_months)"
// @Param        sort query string false "Optional sort field: full_name|patient_code"
// @Param        sort_dir query string false "Optional sort direction: asc|desc"
// @Success      200 {object} util.APIResponse{data=object} "Patients retrieved"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /patient [get]
func ListPatients(c *gin.Context) {
	query := parseQueryParams(c)

	db := middleware.GetDB(c)
	if db == nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Database connection not available",
			Err: fmt.Errorf("db is nil"),
		})
		return
	}

	patients, totalPatient, err := fetchPatients(db, query)
	if err != nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to retrieve patients",
			Err: err,
		})
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg:  "Patients retrieved",
		Data: map[string]interface{}{"total": totalPatient, "total_fetched": len(patients), "patients": patients},
	})
}

type createPatientRequest struct {
	FullName       string   `json:"full_name" example:"John Doe"`
	Gender         string   `json:"gender" example:"Male"`
	DateOfBirth    string   `json:"date_of_birth" example:"1995-05-20"`
	Age            int      `json:"age" example:"30"`
	Job            string   `json:"job" example:"Engineer"`
	Address        string   `json:"address" example:"123 Main St"`
	PhoneNumber    []string `json:"phone_number" example:"081234567890,081234567891"`
	HealthHistory  []string `json:"health_history" example:"Diabetes,Hypertension"`
	SurgeryHistory string   `json:"surgery_history" example:"Appendectomy 2020"`
	PatientCode    string   `json:"patient_code" example:"J001"`
	Password       string   `json:"password,omitempty" example:"password123"`
	Email          string   `json:"email,omitempty" example:"john@example.com"`
	Signature      string   `json:"signature" example:"data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAA..."`
	AttachmentPath []string `json:"attachment_path,omitempty" example:"[\"uploads/attachments/172468112_file.pdf\"]"`
}

func normalizePhoneNumbers(numbers []string) []string {
	result := make([]string, 0, len(numbers))
	seen := make(map[string]struct{}, len(numbers))
	for _, n := range numbers {
		trimmed := strings.TrimSpace(n)
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		result = append(result, trimmed)
	}
	return result
}

func hasDuplicatePatientByNameAndPhone(db *gorm.DB, fullName string, phoneNumbers []string) (bool, error) {
	if len(phoneNumbers) == 0 {
		return false, nil
	}
	phoneSet := make(map[string]struct{}, len(phoneNumbers))
	for _, p := range phoneNumbers {
		phoneSet[p] = struct{}{}
	}

	var matches []model.Patient
	if err := db.Where("full_name = ?", fullName).Find(&matches).Error; err != nil {
		return false, err
	}

	for _, m := range matches {
		stored := strings.Split(m.PhoneNumber, ",")
		for _, sp := range stored {
			if _, ok := phoneSet[strings.TrimSpace(sp)]; ok {
				return true, nil
			}
		}
	}

	return false, nil
}

// errPatientCodeTaken is returned when a patient_code already belongs to
// another live patient. Handlers answer it with a 400.
var errPatientCodeTaken = errors.New("patient_code already registered")

// errPatientDuplicate is returned when a live patient with the same name and
// phone number already exists. Handlers answer it with a 400.
var errPatientDuplicate = errors.New("patient already exists with same name and phone number")

// maxPatientCodeSkips bounds how many taken numbers buildPatientCode steps over
// when the counter lags behind codes that were typed in by hand.
const maxPatientCodeSkips = 1000

// forUpdate turns the next query into a locking read (SELECT ... FOR UPDATE).
// MySQL then blocks other transactions that lock the same rows until this one
// ends, and reads the latest committed data instead of the transaction
// snapshot. SQLite has no row locks and its GORM driver drops the clause.
func forUpdate(tx *gorm.DB) *gorm.DB {
	return tx.Clauses(clause.Locking{Strength: "UPDATE"})
}

// patientCodePrefix returns the counter letter a patient code belongs to:
// its first character, upper-cased, when that is a letter A-Z.
func patientCodePrefix(code string) string {
	if code == "" {
		return ""
	}
	first := strings.ToUpper(code[:1])
	if first < "A" || first > "Z" {
		return ""
	}
	return first
}

// lockPatientCodeCounter locks the patient_codes row of a letter for the rest
// of the transaction and returns it, or nil when the letter has no counter.
//
// Every write that gives a patient a code takes this lock first: creating a
// patient (generated or typed-in code) and changing a code on update. That
// serializes them per letter, so the check that a code is free and the write
// that takes it cannot interleave with another request's. It must be the first
// statement of the transaction, so later plain reads see what was committed
// before the lock was granted.
func lockPatientCodeCounter(tx *gorm.DB, prefix string) (*model.PatientCode, error) {
	if prefix == "" {
		return nil, nil
	}
	var counter model.PatientCode
	err := forUpdate(tx).Where("alphabet = ?", prefix).Order("id DESC").First(&counter).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &counter, nil
}

// buildPatientCode returns the code for a new patient. A requested code is
// used as given, after checking that no live patient holds it. Otherwise the
// next number of the letter's counter is taken, stepping over numbers that a
// typed-in code already holds, and the counter is advanced. The caller must
// hold the counter lock (lockPatientCodeCounter) for prefix.
func buildPatientCode(tx *gorm.DB, counter *model.PatientCode, prefix, requestedCode string) (string, error) {
	if requestedCode != "" {
		if err := ensurePatientCodeAvailable(tx, requestedCode, 0); err != nil {
			return "", err
		}
		return requestedCode, nil
	}

	if counter == nil {
		return "", fmt.Errorf("patient code not found")
	}

	newNumber := counter.Number
	patientCode := ""
	for i := 0; ; i++ {
		if i == maxPatientCodeSkips {
			return "", fmt.Errorf("no free patient code after %s%d", prefix, newNumber)
		}
		newNumber++
		patientCode = fmt.Sprintf("%s%d", prefix, newNumber)
		err := ensurePatientCodeAvailable(tx, patientCode, 0)
		if err == nil {
			break
		}
		if !errors.Is(err, errPatientCodeTaken) {
			return "", err
		}
	}

	if err := tx.Model(&model.PatientCode{}).Where("alphabet = ?", prefix).Updates(map[string]interface{}{
		"number": newNumber,
		"code":   patientCode,
	}).Error; err != nil {
		return "", err
	}

	return patientCode, nil
}

// ensurePatientCodeAvailable returns errPatientCodeTaken when a live patient
// other than excludeID holds patientCode. It is a locking read, so under MySQL
// it sees rows committed after the transaction's snapshot.
func ensurePatientCodeAvailable(tx *gorm.DB, patientCode string, excludeID uint) error {
	query := forUpdate(tx).Model(&model.Patient{}).Where("patient_code = ?", patientCode)
	if excludeID != 0 {
		query = query.Where("id <> ?", excludeID)
	}
	var ids []uint
	if err := query.Limit(1).Pluck("id", &ids).Error; err != nil {
		return err
	}
	if len(ids) > 0 {
		return errPatientCodeTaken
	}
	return nil
}

func maybeCreateUser(tx *gorm.DB, req createPatientRequest) error {
	if !shouldCreateUser(req) {
		return nil
	}

	var existingUser model.User
	if err := tx.Where("email = ?", req.Email).First(&existingUser).Error; err == nil {
		return fmt.Errorf("email already registered")
	} else if err != gorm.ErrRecordNotFound {
		return err
	}

	return tx.Create(&model.User{
		Name:     req.FullName,
		Email:    req.Email,
		Password: util.HashPassword(req.Password),
		RoleID:   2,
	}).Error
}

// shouldCreateUser determines whether a user record should be created for the patient.
func shouldCreateUser(req createPatientRequest) bool {
	if req.Email == "" {
		return false
	}
	if req.Email == "-" {
		return false
	}
	if req.Password == "" {
		return false
	}
	return true
}

func buildPatientModel(req createPatientRequest, patientCode string, phoneNumbers []string, signaturePath string) model.Patient {
	age := req.Age
	if req.DateOfBirth != "" {
		if calculatedAge := util.CalculateAge(req.DateOfBirth); calculatedAge > 0 || req.Age == 0 {
			age = calculatedAge
		}
	}
	return model.Patient{
		FullName:       req.FullName,
		Gender:         req.Gender,
		DateOfBirth:    req.DateOfBirth,
		Age:            age,
		Job:            req.Job,
		Address:        req.Address,
		PhoneNumber:    strings.Join(phoneNumbers, ","),
		PatientCode:    patientCode,
		HealthHistory:  strings.Join(req.HealthHistory, ","),
		SurgeryHistory: req.SurgeryHistory,
		Email:          req.Email,
		Password:       util.HashPassword(req.Password),
		SignaturePath:  signaturePath,
		AttachmentPath: strings.Join(req.AttachmentPath, ","),
	}
}

const maxSignatureBytes = 1 << 20

// maxSignatureEncodedLen is the base64 length of maxSignatureBytes plus room
// for a "data:image/png;base64," prefix.
const maxSignatureEncodedLen = (maxSignatureBytes+2)/3*4 + 64

var pngMagic = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}

func saveSignatureFile(base64Data string) (string, error) {
	if base64Data == "" {
		return "", nil
	}

	// Reject oversized input before decoding allocates the decoded buffer.
	if len(base64Data) > maxSignatureEncodedLen {
		return "", fmt.Errorf("signature image exceeds %d bytes", maxSignatureBytes)
	}

	// The base64Data can be a data-url: "data:image/png;base64,iVBORw0KGgoAAAANS..."
	commaIdx := strings.Index(base64Data, ",")
	rawBase64 := base64Data
	if commaIdx != -1 {
		rawBase64 = base64Data[commaIdx+1:]
	}

	// Decode the base64 data
	decoded, err := base64.StdEncoding.DecodeString(rawBase64)
	if err != nil {
		return "", fmt.Errorf("failed to decode base64 signature: %w", err)
	}
	// Signatures are served as .png, so only store real PNG data.
	if len(decoded) > maxSignatureBytes {
		return "", fmt.Errorf("signature image exceeds %d bytes", maxSignatureBytes)
	}
	if !bytes.HasPrefix(decoded, pngMagic) {
		return "", fmt.Errorf("signature must be a PNG image")
	}

	// Ensure the directory exists
	dir := "uploads/signatures"
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create directory %s: %w", dir, err)
	}

	// Generate a unique filename using timestamp and some random bytes
	timestamp := time.Now().UnixNano()
	randBytes := make([]byte, 4)
	_, _ = rand.Read(randBytes)
	filename := fmt.Sprintf("%d_%x.png", timestamp, randBytes)
	filepathStr := filepath.Join(dir, filename)

	// Save to file
	if err := os.WriteFile(filepathStr, decoded, 0644); err != nil {
		return "", fmt.Errorf("failed to write signature file: %w", err)
	}

	return filepath.ToSlash(filepathStr), nil
}

// CreatePatient godoc
// @Summary      Create a new patient
// @Description  Register a new patient (public endpoint - no authentication required)
// @Tags         Patient
// @Accept       json
// @Produce      json
// @Param        request body createPatientRequest true "Patient information"
// @Success      200 {object} util.APIResponse "Patient created"
// @Failure      400 {object} util.APIResponse "Invalid request or patient already exists"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /patient [post]
func CreatePatient(c *gin.Context) {
	patientRequest := createPatientRequest{}

	if err := c.ShouldBindJSON(&patientRequest); err != nil {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Invalid request body",
			Err: err,
		})
		return
	}

	// Validate and normalize inputs
	normalizedPhones, err := prepareCreatePatient(&patientRequest)
	if err != nil {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Patient payload is empty or missing required fields",
			Err: err,
		})
		return
	}

	db := middleware.GetDB(c)
	if db == nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Database connection not available",
			Err: fmt.Errorf("db is nil"),
		})
		return
	}

	// Preliminary duplicate check before transaction to fail fast
	duplicate, err := hasDuplicatePatientByNameAndPhone(db, patientRequest.FullName, normalizedPhones)
	if err != nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to check existing patient",
			Err: err,
		})
		return
	}
	if duplicate {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Patient already exists with same name and phone number",
			Err: fmt.Errorf("patient duplicate detected"),
		})
		return
	}

	// Save signature if provided
	var signaturePath string
	if patientRequest.Signature != "" {
		var err error
		signaturePath, err = saveSignatureFile(patientRequest.Signature)
		if err != nil {
			util.CallUserError(c, util.APIErrorParams{
				Msg: "Failed to save signature image",
				Err: err,
			})
			return
		}
	}

	// Perform creation inside a transaction (extracted)
	if err := db.Transaction(func(tx *gorm.DB) error {
		return createPatientInTx(tx, patientRequest, normalizedPhones, signaturePath)
	}); err != nil {
		// Clean up the created signature file if database transaction fails
		if signaturePath != "" {
			_ = os.Remove(signaturePath)
		}
		if errors.Is(err, errPatientCodeTaken) {
			util.CallUserError(c, util.APIErrorParams{
				Msg: "Patient code is already used by another patient",
				Err: err,
			})
			return
		}
		if errors.Is(err, errPatientDuplicate) {
			util.CallUserError(c, util.APIErrorParams{
				Msg: "Patient already exists with same name and phone number",
				Err: err,
			})
			return
		}
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to create patient",
			Err: err,
		})
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg:  "Patient created",
		Data: nil,
	})
}

// prepareCreatePatient validates and normalizes the incoming patient request.
// Returns normalized phone numbers or an error when payload is invalid.
func prepareCreatePatient(req *createPatientRequest) ([]string, error) {
	req.FullName = util.NormalizeName(req.FullName)
	req.PatientCode = strings.TrimSpace(req.PatientCode)
	normalizedPhones := normalizePhoneNumbers(req.PhoneNumber)
	if req.FullName == "" || len(normalizedPhones) == 0 {
		return nil, fmt.Errorf("invalid payload")
	}
	return normalizedPhones, nil
}

// createPatientInTx performs the DB operations inside a transaction.
// It first locks the patient_codes row of the code's letter, so concurrent
// creates for that letter (a double-submitted form included) run one at a
// time: the second one then sees the first one's patient and code.
func createPatientInTx(tx *gorm.DB, req createPatientRequest, normalizedPhones []string, signaturePath string) error {
	prefix := getInitials(req.FullName)
	if req.PatientCode != "" {
		prefix = patientCodePrefix(req.PatientCode)
	}
	counter, err := lockPatientCodeCounter(tx, prefix)
	if err != nil {
		return err
	}

	// Re-check for duplicate patient inside the transaction, as a locking read
	// so it sees patients committed while this request waited for the lock.
	duplicate, err := hasDuplicatePatientByNameAndPhone(forUpdate(tx), req.FullName, normalizedPhones)
	if err != nil {
		return err
	}
	if duplicate {
		return errPatientDuplicate
	}

	patientCode, err := buildPatientCode(tx, counter, prefix, req.PatientCode)
	if err != nil {
		return err
	}

	if err := maybeCreateUser(tx, req); err != nil {
		return err
	}

	patient := buildPatientModel(req, patientCode, normalizedPhones, signaturePath)
	if err := tx.Create(&patient).Error; err != nil {
		return err
	}
	return nil
}

// UpdatePatient godoc
// @Summary      Update patient information
// @Description  Update an existing patient's information
// @Tags         Patient
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path string true "Patient ID"
// @Param        request body model.UpdatePatientRequest true "Updated patient information"
// @Success      200 {object} util.APIResponse{data=model.Patient} "Patient updated"
// @Failure      400 {object} util.APIResponse "Invalid request or patient not found"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /patient/{id} [patch]
func UpdatePatient(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Missing patient ID",
			Err: fmt.Errorf("patient ID is required"),
		})
		return
	}

	req := model.UpdatePatientRequest{}
	if err := c.ShouldBindJSON(&req); err != nil {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Invalid request body",
			Err: err,
		})
		return
	}

	db := middleware.GetDB(c)
	if db == nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Database connection not available",
			Err: fmt.Errorf("db is nil"),
		})
		return
	}

	_, existingPatient, err := getPatientByID(c, db)
	if err != nil {
		return
	}
	if err := ensureCallerMayEditPatient(c, db, existingPatient); err != nil {
		return
	}

	previousCode := existingPatient.PatientCode
	mergeUpdatePatient(&existingPatient, req)

	// Save signature if provided in the update request
	if req.Signature != nil {
		sig := *req.Signature
		if sig == "" {
			// If empty string is sent, clear the signature path
			if existingPatient.SignaturePath != "" {
				_ = os.Remove(existingPatient.SignaturePath)
				existingPatient.SignaturePath = ""
			}
		} else if strings.HasPrefix(sig, "data:") {
			// If it's a new base64 signature, decode and save it
			newPath, err := saveSignatureFile(sig)
			if err != nil {
				util.CallUserError(c, util.APIErrorParams{
					Msg: "Failed to save new signature image",
					Err: err,
				})
				return
			}
			// Clean up old signature file if it exists
			if existingPatient.SignaturePath != "" {
				_ = os.Remove(existingPatient.SignaturePath)
			}
			existingPatient.SignaturePath = newPath
		}
	}

	if err := db.Transaction(func(tx *gorm.DB) error {
		return savePatientInTx(tx, &existingPatient, previousCode)
	}); err != nil {
		if errors.Is(err, errPatientCodeTaken) {
			util.CallUserError(c, util.APIErrorParams{
				Msg: "Patient code is already used by another patient",
				Err: err,
			})
			return
		}
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to update patient",
			Err: err,
		})
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg:  "Patient updated",
		Data: existingPatient,
	})
}

// savePatientInTx saves an updated patient. When its code changed it first
// takes the code's counter lock and checks that no other live patient holds
// the new code, the same way createPatientInTx does.
func savePatientInTx(tx *gorm.DB, patient *model.Patient, previousCode string) error {
	if patient.PatientCode != previousCode {
		if _, err := lockPatientCodeCounter(tx, patientCodePrefix(patient.PatientCode)); err != nil {
			return err
		}
		if err := ensurePatientCodeAvailable(tx, patient.PatientCode, patient.ID); err != nil {
			return err
		}
	}
	return tx.Save(patient).Error
}

// mergeUpdatePatient merges non-zero/empty fields from req into existing.
func mergeUpdatePatient(existing *model.Patient, req model.UpdatePatientRequest) {
	updatePatientPhones(existing, req.PhoneNumber)
	updatePatientBasic(existing, req)
	updatePatientPassword(existing, req.Password)
}

// updatePatientPhones normalizes and merges phone numbers into existing patient
func updatePatientPhones(existing *model.Patient, phones []string) {
	if len(phones) == 0 {
		return
	}
	normalized := normalizePhoneNumbers(phones)
	if len(normalized) > 0 {
		existing.PhoneNumber = strings.Join(normalized, ",")
	}
}

// updatePatientBasic updates non-sensitive basic fields
func updatePatientBasic(existing *model.Patient, req model.UpdatePatientRequest) {
	updatePatientIdentity(existing, req)
	updatePatientDetails(existing, req)
}

// updatePatientIdentity updates identity-like fields
func updatePatientIdentity(existing *model.Patient, req model.UpdatePatientRequest) {
	if req.FullName != "" {
		existing.FullName = util.NormalizeName(req.FullName)
	}
	if code := strings.TrimSpace(req.PatientCode); code != "" {
		existing.PatientCode = code
	}
	if req.Email != "" {
		existing.Email = req.Email
	}
}

// updatePatientDetails updates non-identity profile fields
func updatePatientDetails(existing *model.Patient, req model.UpdatePatientRequest) {
	if req.Gender != "" {
		existing.Gender = req.Gender
	}
	if req.DateOfBirth != "" {
		existing.DateOfBirth = req.DateOfBirth
		existing.Age = util.CalculateAge(req.DateOfBirth)
	} else if req.Age != 0 {
		existing.Age = req.Age
	}
	if req.Job != "" {
		existing.Job = req.Job
	}
	if req.Address != "" {
		existing.Address = req.Address
	}
	if req.HealthHistory != "" {
		existing.HealthHistory = req.HealthHistory
	}
	if req.SurgeryHistory != "" {
		existing.SurgeryHistory = req.SurgeryHistory
	}
	if req.AttachmentPath != nil {
		existing.AttachmentPath = strings.Join(*req.AttachmentPath, ",")
	}
}

// updatePatientPassword handles password hashing and update
func updatePatientPassword(existing *model.Patient, password string) {
	if password == "" {
		return
	}
	existing.Password = util.HashPassword(password)
}

func getInitials(fullName string) string {
	words := strings.Fields(fullName)
	initials := ""
	if len(words) > 0 && len(words[0]) > 0 {
		initials = strings.ToUpper(string(words[0][0]))
	}
	return initials
}

func getPatientByID(c *gin.Context, db *gorm.DB) (string, model.Patient, error) {
	id := c.Param("id")
	if id == "" {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Missing patient ID",
			Err: fmt.Errorf("patient ID is required"),
		})
		return "", model.Patient{}, fmt.Errorf("patient ID is required")
	}

	var patient model.Patient
	if err := db.First(&patient, id).Error; err != nil {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Patient not found",
			Err: err,
		})
		return "", model.Patient{}, err
	}

	return id, patient, nil
}

// ensureCallerMayEditPatient refuses a therapist edits to a patient they have
// never treated. Therapists may read every patient (issue #338), but only update
// their own. It responds to the client itself when it returns an error.
func ensureCallerMayEditPatient(c *gin.Context, db *gorm.DB, patient model.Patient) error {
	therapistID, isTherapist, err := callerTherapistID(c, db)
	if !isTherapist {
		return nil
	}
	if err != nil {
		handleSessionError(c, err)
		return err
	}
	treated, err := therapistHasTreatedPatient(db, therapistID, patient.PatientCode)
	if err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to check patient access", Err: err})
		return err
	}
	if !treated {
		// Same response as a missing patient, so IDs of other patients are not confirmed.
		err := fmt.Errorf("record not found")
		util.CallUserError(c, util.APIErrorParams{Msg: "Patient not found", Err: err})
		return err
	}
	return nil
}

// DeletePatient godoc
// @Summary      Delete a patient
// @Description  Soft delete a patient by ID
// @Tags         Patient
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path string true "Patient ID"
// @Success      200 {object} util.APIResponse "Patient deleted"
// @Failure      400 {object} util.APIResponse "Patient not found"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /patient/{id} [delete]
func DeletePatient(c *gin.Context) {
	db := middleware.GetDB(c)
	if db == nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Database connection not available",
			Err: fmt.Errorf("db is nil"),
		})
		return
	}

	_, patient, err := getPatientByID(c, db)
	if err != nil {
		return
	}

	if err := db.Delete(&patient).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to delete patient",
			Err: err,
		})
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg: "Patient deleted",
	})
}

// GetPatientInfo godoc
// @Summary      Get patient information
// @Description  Get detailed information about a specific patient
// @Tags         Patient
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path string true "Patient ID"
// @Success      200 {object} util.APIResponse{data=model.Patient} "Patient retrieved"
// @Failure      400 {object} util.APIResponse "Patient not found"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /patient/{id} [get]
func GetPatientInfo(c *gin.Context) {
	db := middleware.GetDB(c)
	if db == nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Database connection not available",
			Err: fmt.Errorf("db is nil"),
		})
		return
	}

	_, patient, err := getPatientByID(c, db)
	if err != nil {
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg:  "Patient retrieved",
		Data: patient,
	})
}

// UploadAttachment godoc
// @Summary      Upload an attachment for a patient
// @Description  Upload a doc/file attachment up to 10MB
// @Tags         Patient
// @Accept       multipart/form-data
// @Produce      json
// @Param        file formData file true "Attachment file"
// @Success      200 {object} util.APIResponse "File uploaded successfully"
// @Failure      400 {object} util.APIResponse "Invalid request or file size too large"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /patient/upload [post]
func UploadAttachment(c *gin.Context) {
	// Limit request size to slightly above 10MB to account for headers/multipart overhead
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 10.5*1024*1024)

	file, header, err := c.Request.FormFile("file")
	if err != nil {
		// Check if error is due to request body size limit
		if err.Error() == "http: request body too large" || strings.Contains(err.Error(), "too large") {
			util.CallUserError(c, util.APIErrorParams{
				Msg: "File size exceeds the 10MB limit",
				Err: err,
			})
			return
		}
		util.CallUserError(c, util.APIErrorParams{
			Msg: "No file was uploaded",
			Err: err,
		})
		return
	}
	defer file.Close()

	if header.Size > 10*1024*1024 {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "File size exceeds the 10MB limit",
			Err: fmt.Errorf("file size %d exceeds 10MB limit", header.Size),
		})
		return
	}

	// This endpoint is public (patient self-registration), so only accept
	// document and image formats whose content matches the extension. HTML,
	// SVG and other active content would otherwise be served back to staff.
	head, err := readUploadHead(file)
	if err != nil || len(head) == 0 {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Empty files are not allowed",
			Err: fmt.Errorf("uploaded file is empty"),
		})
		return
	}
	if !isAllowedPatientAttachmentType(header.Filename, head) {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Invalid file type. Allowed types: pdf, doc, docx, jpeg, png, heic",
			Err: fmt.Errorf("unsupported file extension or format"),
		})
		return
	}

	dir := "uploads/attachments"
	if err := os.MkdirAll(dir, 0755); err != nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to create upload directory",
			Err: err,
		})
		return
	}

	// Generate a unique filename using timestamp and sanitizing original name
	filename := fmt.Sprintf("%d_%s", time.Now().UnixNano(), safeUploadName(header.Filename))
	filePath := filepath.Join(dir, filename)

	if err := c.SaveUploadedFile(header, filePath); err != nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to save file",
			Err: err,
		})
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg: "File uploaded successfully",
		Data: gin.H{
			"file_path": filePath,
		},
	})
}
