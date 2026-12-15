package endpoint

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ariebrainware/basis-data-ltt/middleware"
	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/util"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type transactionItemRequest struct {
	ItemID   uint   `json:"item_id"`
	Quantity int    `json:"quantity"`
	Price    *int64 `json:"price,omitempty"`
}

type updateTransactionRequest struct {
	Amount         *int64                   `json:"amount"`
	Remarks        *string                  `json:"remarks"`
	PaymentMethod  *string                  `json:"payment_method"`
	PaymentStatus  *string                  `json:"payment_status"`
	AttachmentPath *string                  `json:"attachment_path"`
	Items          []transactionItemRequest `json:"items"`
}

type transactionUserError struct {
	msg string
}

func (e *transactionUserError) Error() string {
	return e.msg
}

func isValidTransactionPaymentStatus(status string) bool {
	validStatuses := map[string]bool{
		"unpaid":  true,
		"partial": true,
		"paid":    true,
	}

	return validStatuses[status]
}

func isValidTransactionPaymentMethod(method string) bool {
	validMethods := map[string]bool{
		"cash":             true,
		"transfer_or_qris": true,
		"debit":            true,
	}

	return validMethods[method]
}

func getTransactionIDParam(c *gin.Context) (string, bool) {
	id := c.Param("id")
	if id == "" {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Missing transaction ID",
			Err: fmt.Errorf("transaction ID is required"),
		})
		return "", false
	}
	return id, true
}

type transactionDateScope struct {
	startDate string
	endDate   string
}

func normalizeTransactionDate(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("date is required")
	}

	if len(raw) >= 10 {
		candidate := raw[:10]
		if _, err := time.Parse("2006-01-02", candidate); err == nil {
			return candidate, nil
		}
	}

	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		return parsed.Format("2006-01-02"), nil
	}

	if _, err := time.Parse("2006-01-02", raw); err != nil {
		return "", err
	}

	return raw, nil
}

func getTransactionDateScope(c *gin.Context) (transactionDateScope, error) {
	treatmentDate := c.Query("treatment_date")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")

	hasTreatmentDate := treatmentDate != ""
	hasRange := startDate != "" || endDate != ""

	if hasTreatmentDate && hasRange {
		return transactionDateScope{}, fmt.Errorf("use either treatment_date or start_date/end_date")
	}

	if hasRange {
		if startDate == "" || endDate == "" {
			return transactionDateScope{}, fmt.Errorf("both start_date and end_date are required")
		}

		normalizedStart, err := normalizeTransactionDate(startDate)
		if err != nil {
			return transactionDateScope{}, err
		}

		normalizedEnd, err := normalizeTransactionDate(endDate)
		if err != nil {
			return transactionDateScope{}, err
		}

		if normalizedStart > normalizedEnd {
			return transactionDateScope{}, fmt.Errorf("start_date must be before or equal to end_date")
		}

		return transactionDateScope{startDate: normalizedStart, endDate: normalizedEnd}, nil
	}

	if hasTreatmentDate {
		normalizedDate, err := normalizeTransactionDate(treatmentDate)
		if err != nil {
			return transactionDateScope{}, err
		}

		return transactionDateScope{startDate: normalizedDate, endDate: normalizedDate}, nil
	}

	return transactionDateScope{}, nil
}

func applyTransactionDateScope(query *gorm.DB, scope transactionDateScope) *gorm.DB {
	if scope.startDate == "" {
		return query
	}

	endParsed, err := time.Parse("2006-01-02", scope.endDate)
	if err != nil {
		if scope.startDate == scope.endDate {
			return query.Where("DATE(treatments.treatment_date) = ?", scope.startDate)
		}
		return query.Where("DATE(treatments.treatment_date) BETWEEN ? AND ?", scope.startDate, scope.endDate)
	}

	nextDay := endParsed.AddDate(0, 0, 1).Format("2006-01-02")
	return query.Where("treatments.treatment_date >= ? AND treatments.treatment_date < ?", scope.startDate, nextDay)
}

func calculateTransactionAmountAndAdjustItems(tx *gorm.DB, therapistID uint, items []transactionItemRequest) (int64, error) {
	var pricing model.Pricing
	if err := tx.Model(&model.Pricing{}).Where("therapist_id = ?", therapistID).Order("id DESC").First(&pricing).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, &transactionUserError{msg: "pricing not found for therapist"}
		}
		return 0, err
	}

	totalAmount := pricing.Price
	if len(items) == 0 {
		return totalAmount, nil
	}

	aggregatedQuantities := make(map[uint]int)
	itemPrices := make(map[uint]int64)
	for _, itemRequest := range items {
		if itemRequest.ItemID == 0 {
			return 0, &transactionUserError{msg: "item_id is required for each item"}
		}
		if itemRequest.Quantity <= 0 {
			return 0, &transactionUserError{msg: "item quantity must be greater than 0"}
		}
		aggregatedQuantities[itemRequest.ItemID] += itemRequest.Quantity
		if itemRequest.Price != nil {
			itemPrices[itemRequest.ItemID] = *itemRequest.Price
		}
	}

	itemIDs := make([]uint, 0, len(aggregatedQuantities))
	for itemID := range aggregatedQuantities {
		itemIDs = append(itemIDs, itemID)
	}
	sort.Slice(itemIDs, func(i, j int) bool { return itemIDs[i] < itemIDs[j] })

	for _, itemID := range itemIDs {
		quantity := aggregatedQuantities[itemID]

		var item model.Item
		if err := tx.Where("id = ? AND deleted_at IS NULL", itemID).First(&item).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return 0, &transactionUserError{msg: fmt.Sprintf("item %d not found", itemID)}
			}
			return 0, err
		}

		if item.Quantity < quantity {
			return 0, &transactionUserError{msg: fmt.Sprintf("insufficient stock for item %d", itemID)}
		}

		newQuantity := item.Quantity - quantity
		if err := tx.Model(&item).Update("quantity", newQuantity).Error; err != nil {
			return 0, err
		}

		price := item.Price
		if customPrice, exists := itemPrices[itemID]; exists {
			price = customPrice
		}
		totalAmount += int64(quantity) * price
	}

	return totalAmount, nil
}

// ListTransactions godoc
// @Summary      List all transactions
// @Description  Get a paginated list of transaction records
// @Tags         Transaction
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        limit query int false "Limit number of results" default(100)
// @Param        offset query int false "Offset for pagination" default(0)
// @Param        treatment_date query string false "Filter by treatment date (YYYY-MM-DD). Also accepts RFC3339 datetime."
// @Param        start_date query string false "Start date for a date range filter (YYYY-MM-DD)."
// @Param        end_date query string false "End date for a date range filter (YYYY-MM-DD)."
// @Success      200 {object} util.APIResponse{data=model.ListTransactionsResponseData} "Transactions retrieved"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /transaction [get]
func ListTransactions(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	dateScope, err := getTransactionDateScope(c)
	if err != nil {
		util.CallUserError(c, util.APIErrorParams{Msg: "Invalid date filter. Use treatment_date or start_date/end_date with YYYY-MM-DD or RFC3339 values", Err: err})
		return
	}

	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}

	var transactions []model.ListTransactionResponse
	txQuery := db.Model(&model.Transaction{}).
		Select("transactions.*, patients.full_name as patient_name, treatments.treatment_date, therapists.full_name as therapist_name, COALESCE(therapists.night_shift, false) as therapist_night_shift").
		Joins("LEFT JOIN treatments ON treatments.id = transactions.treatment_id AND treatments.deleted_at IS NULL").
		Joins("LEFT JOIN patients ON patients.patient_code = treatments.patient_code AND patients.deleted_at IS NULL").
		Joins("LEFT JOIN therapists ON therapists.id = transactions.therapist_id AND therapists.deleted_at IS NULL")

	txQuery = applyTransactionDateScope(txQuery, dateScope)

	if err := txQuery.
		Order("transactions.id DESC").
		Limit(limit).
		Offset(offset).
		Find(&transactions).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to retrieve transactions", Err: err})
		return
	}
	for i := range transactions {
		transactions[i].ApplyNightSession()
	}

	// Calculate summary for the same filter scope as transaction list.
	summaryScope := dateScope

	// Consolidated summary query for total amount and payment status counts
	var summaryAgg struct {
		TotalAmount int64 `gorm:"column:total_amount"`
		Paid        int64 `gorm:"column:paid_count"`
		Partial     int64 `gorm:"column:partial_count"`
		Unpaid      int64 `gorm:"column:unpaid_count"`
	}

	if err := applyTransactionDateScope(db.Model(&model.Transaction{}), summaryScope).
		Select(`COALESCE(SUM(transactions.amount), 0) AS total_amount,
			COALESCE(SUM(CASE WHEN transactions.payment_status = 'paid' THEN 1 ELSE 0 END), 0) AS paid_count,
			COALESCE(SUM(CASE WHEN transactions.payment_status = 'partial' THEN 1 ELSE 0 END), 0) AS partial_count,
			COALESCE(SUM(CASE WHEN transactions.payment_status = 'unpaid' THEN 1 ELSE 0 END), 0) AS unpaid_count`).
		Joins("LEFT JOIN treatments ON treatments.id = transactions.treatment_id AND treatments.deleted_at IS NULL").
		Scan(&summaryAgg).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to calculate transaction summary", Err: err})
		return
	}

	statusSummary := model.PaymentStatusSummary{
		Paid:    summaryAgg.Paid,
		Partial: summaryAgg.Partial,
		Unpaid:  summaryAgg.Unpaid,
	}
	totalAmount := summaryAgg.TotalAmount

	// Therapist patient counts
	var therapistPatientCounts []model.TherapistPatientCount
	if err := applyTransactionDateScope(db.Model(&model.Treatment{}), summaryScope).
		Select("therapists.full_name as therapist_name, COUNT(DISTINCT treatments.patient_code) as patient_count").
		Joins("LEFT JOIN therapists ON therapists.id = treatments.therapist_id AND therapists.deleted_at IS NULL").
		Group("therapists.id, therapists.full_name").
		Order("therapists.full_name").
		Scan(&therapistPatientCounts).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to calculate therapist patient counts", Err: err})
		return
	}

	summary := model.TransactionSummary{
		TotalAmount:            totalAmount,
		PaymentStatusCounts:    statusSummary,
		TherapistPatientCounts: therapistPatientCounts,
	}

	responseData := model.ListTransactionsResponseData{
		Transactions: transactions,
		Summary:      summary,
	}

	util.CallSuccessOK(c, util.APISuccessParams{Msg: "Transactions retrieved", Data: responseData})
}

// GetTransactionInfo godoc
// @Summary      Get transaction information
// @Description  Retrieve a transaction record by ID
// @Tags         Transaction
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path string true "Transaction ID"
// @Success      200 {object} util.APIResponse{data=model.Transaction} "Transaction retrieved"
// @Failure      400 {object} util.APIResponse "Invalid ID or transaction not found"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /transaction/{id} [get]
func GetTransactionInfo(c *gin.Context) {
	id, ok := getTransactionIDParam(c)
	if !ok {
		return
	}

	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}

	var transaction model.Transaction
	if err := db.First(&transaction, id).Error; err != nil {
		util.CallUserError(c, util.APIErrorParams{Msg: "Transaction not found", Err: err})
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{Msg: "Transaction retrieved", Data: transaction})
}

// UpdateTransaction godoc
// @Summary      Update a transaction
// @Description  Update transaction information by ID. Only provided fields will be updated.
// @Tags         Transaction
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path string true "Transaction ID"
// @Param        request body updateTransactionRequest true "Updated transaction information"
// @Success      200 {object} util.APIResponse{data=model.Transaction} "Transaction updated"
// @Failure      400 {object} util.APIResponse "Invalid request or transaction not found"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /transaction/{id} [patch]
func UpdateTransaction(c *gin.Context) {
	id, ok := getTransactionIDParam(c)
	if !ok {
		return
	}

	var req updateTransactionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body", Err: err})
		return
	}

	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}

	var transaction model.Transaction
	if err := db.First(&transaction, id).Error; err != nil {
		util.CallUserError(c, util.APIErrorParams{Msg: "Transaction not found", Err: err})
		return
	}

	err := db.Transaction(func(tx *gorm.DB) error {
		updates := map[string]interface{}{}

		if req.Amount != nil {
			if *req.Amount < 0 {
				return &transactionUserError{msg: "Invalid request body: amount must be >= 0"}
			}
			updates["amount"] = *req.Amount
		}

		if len(req.Items) > 0 {
			// Refund stock of currently associated items first
			for _, existingItem := range transaction.Items {
				var item model.Item
				if err := tx.Where("id = ? AND deleted_at IS NULL", existingItem.ItemID).First(&item).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						continue
					}
					return err
				}
				newQuantity := item.Quantity + existingItem.Quantity
				if err := tx.Model(&item).Update("quantity", newQuantity).Error; err != nil {
					return err
				}
			}

			computedAmount, err := calculateTransactionAmountAndAdjustItems(tx, transaction.TherapistID, req.Items)
			if err != nil {
				return err
			}
			updates["amount"] = computedAmount

			var modelItems []model.TransactionItem
			for _, itemReq := range req.Items {
				price := int64(0)
				if itemReq.Price != nil {
					price = *itemReq.Price
				} else {
					var item model.Item
					if err := tx.Where("id = ? AND deleted_at IS NULL", itemReq.ItemID).First(&item).Error; err == nil {
						price = item.Price
					}
				}
				modelItems = append(modelItems, model.TransactionItem{
					ItemID:   itemReq.ItemID,
					Quantity: itemReq.Quantity,
					Price:    price,
				})
			}
			itemsJSON, err := json.Marshal(modelItems)
			if err != nil {
				return err
			}
			updates["items"] = string(itemsJSON)
		}

		if req.Remarks != nil {
			updates["remarks"] = *req.Remarks
		}

		if req.PaymentMethod != nil {
			if !isValidTransactionPaymentMethod(*req.PaymentMethod) {
				return &transactionUserError{msg: "Invalid request body: payment_method must be 'cash', 'transfer_or_qris', or 'debit'"}
			}
			updates["payment_method"] = *req.PaymentMethod
		}

		if req.PaymentStatus != nil {
			if !isValidTransactionPaymentStatus(*req.PaymentStatus) {
				return &transactionUserError{msg: "Invalid request body: payment_status must be 'paid', 'partial', or 'unpaid'"}
			}
			updates["payment_status"] = *req.PaymentStatus
		}

		if req.AttachmentPath != nil {
			updates["attachment_path"] = *req.AttachmentPath
		}

		if len(updates) == 0 {
			return &transactionUserError{msg: "No fields to update"}
		}

		if err := tx.Model(&transaction).Updates(updates).Error; err != nil {
			return err
		}

		return tx.First(&transaction, transaction.ID).Error
	})
	if err != nil {
		var userErr *transactionUserError
		if errors.As(err, &userErr) {
			util.CallUserError(c, util.APIErrorParams{Msg: userErr.msg, Err: err})
			return
		}
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to update transaction", Err: err})
		return
	}

	if err := db.First(&transaction, transaction.ID).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to reload transaction", Err: err})
		return
	}

	util.CallSuccessOK(c, util.APISuccessParams{Msg: "Transaction updated", Data: transaction})
}

func isValidHEICContent(fileContent []byte) bool {
	if len(fileContent) < 12 {
		return false
	}

	if string(fileContent[4:8]) != "ftyp" {
		return false
	}

	majorBrand := string(fileContent[8:12])
	if majorBrand == "heic" || majorBrand == "heix" || majorBrand == "hevc" || majorBrand == "hevx" || majorBrand == "mif1" || majorBrand == "msf1" {
		return true
	}

	if len(fileContent) < 16 {
		return false
	}

	boxSize := int(binary.BigEndian.Uint32(fileContent[0:4]))
	if boxSize <= 16 || boxSize > len(fileContent) {
		boxSize = len(fileContent)
	}

	for i := 16; i+4 <= boxSize; i += 4 {
		brand := string(fileContent[i : i+4])
		if brand == "heic" || brand == "heix" || brand == "hevc" || brand == "hevx" || brand == "mif1" || brand == "msf1" {
			return true
		}
	}

	return false
}

func isAllowedTransactionAttachmentType(filename string, fileContent []byte) bool {
	ext := strings.ToLower(filepath.Ext(filename))
	allowedExts := map[string]bool{
		".pdf":  true,
		".jpg":  true,
		".jpeg": true,
		".png":  true,
		".heic": true,
	}

	if !allowedExts[ext] {
		return false
	}

	if len(fileContent) == 0 {
		return false
	}

	switch ext {
	case ".pdf":
		return bytes.HasPrefix(fileContent, []byte("%PDF-"))
	case ".jpg", ".jpeg":
		return len(fileContent) >= 3 && fileContent[0] == 0xFF && fileContent[1] == 0xD8 && fileContent[2] == 0xFF
	case ".png":
		return bytes.HasPrefix(fileContent, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'})
	case ".heic":
		return isValidHEICContent(fileContent)
	}

	return false
}

// UploadTransactionAttachment godoc
// @Summary      Upload an attachment for a transaction
// @Description  Upload an attachment file (pdf, jpeg, png, heic) up to 5MB
// @Tags         Transaction
// @Accept       multipart/form-data
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        file formData file true "Attachment file (pdf, jpeg, png, heic up to 5MB)"
// @Success      200 {object} util.APIResponse "File uploaded successfully"
// @Failure      400 {object} util.APIResponse "Invalid request, invalid file type, or file size too large"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /transaction/upload [post]
func UploadTransactionAttachment(c *gin.Context) {
	// Limit request size to 5.5MB to account for headers/multipart overhead
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, int64(5.5*1024*1024))

	file, header, err := c.Request.FormFile("file")
	if err != nil {
		if err.Error() == "http: request body too large" || strings.Contains(err.Error(), "too large") {
			util.CallUserError(c, util.APIErrorParams{
				Msg: "File size exceeds the 5MB limit",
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

	if header.Size > 5*1024*1024 {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "File size exceeds the 5MB limit",
			Err: fmt.Errorf("file size %d exceeds 5MB limit", header.Size),
		})
		return
	}

	buf := make([]byte, 512)
	n, _ := file.Read(buf)
	if seeker, ok := file.(io.ReadSeeker); ok {
		_, _ = seeker.Seek(0, io.SeekStart)
	}

	if n == 0 {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Empty files are not allowed",
			Err: fmt.Errorf("uploaded file is empty"),
		})
		return
	}

	if !isAllowedTransactionAttachmentType(header.Filename, buf[:n]) {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Invalid file type. Allowed types: pdf, jpeg, png, heic",
			Err: fmt.Errorf("unsupported file extension or format for %s", header.Filename),
		})
		return
	}

	dir := "storage/attachments"
	if err := os.MkdirAll(dir, 0755); err != nil {
		util.CallServerError(c, util.APIErrorParams{
			Msg: "Failed to create upload directory",
			Err: err,
		})
		return
	}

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

// DownloadTransactionAttachment godoc
// @Summary      Download a transaction attachment file
// @Description  Download an attachment file for a transaction (Admin only)
// @Tags         Transaction
// @Produce      octet-stream
// @Security     BearerAuth
// @Security     SessionToken
// @Param        filename path string true "Attachment filename"
// @Success      200 {file} file "Attachment binary content"
// @Failure      400 {object} util.APIResponse "Invalid filename"
// @Failure      404 {object} util.APIResponse "Attachment not found"
// @Router       /transaction/attachment/{filename} [get]
func sanitizeAttachmentFilename(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("missing filename parameter")
	}

	clean := filepath.Clean(raw)
	filenamePattern := regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	if clean != raw ||
		clean == "." || clean == ".." || clean == "/" || clean == "" ||
		strings.ContainsAny(clean, `/\`) ||
		strings.Contains(clean, "..") ||
		!filenamePattern.MatchString(clean) {
		return "", fmt.Errorf("directory traversal or invalid path detected")
	}

	return clean, nil
}

func resolveAttachmentPath(baseDir, filename string) (string, error) {
	if filename == "" || filename == "." || filename == ".." || strings.ContainsAny(filename, `/\`) {
		return "", fmt.Errorf("invalid filename")
	}

	baseAbs, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}

	baseCanonical, err := filepath.EvalSymlinks(baseAbs)
	if err != nil {
		// If base does not exist yet, keep absolute base as canonical fallback.
		if os.IsNotExist(err) {
			baseCanonical = baseAbs
		} else {
			return "", err
		}
	}

	candidateAbs := filepath.Clean(filepath.Join(baseCanonical, filename))
	rel, err := filepath.Rel(baseCanonical, candidateAbs)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("resolved path escapes base directory")
	}

	return candidateAbs, nil
}

func DownloadTransactionAttachment(c *gin.Context) {
	rawFilename := c.Param("filename")
	safeFilename, sanitizeErr := sanitizeAttachmentFilename(rawFilename)
	if sanitizeErr != nil {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "Invalid filename",
			Err: sanitizeErr,
		})
		return
	}

	// Every attachment alias reaches this handler, so access is decided by
	// the caller's role rather than the route: transaction receipts are not
	// for therapists.
	financeAccess := canReadFinanceAttachments(c)

	if financeAccess {
		primaryPath, err := resolveAttachmentPath("storage/attachments", safeFilename)
		if err == nil {
			if fi, statErr := os.Stat(primaryPath); statErr == nil && !fi.IsDir() {
				serveAttachmentFile(c, primaryPath)
				return
			}
		}
	}

	// Legacy path, shared by patient/treatment files and older receipts.
	legacyPath, err := resolveAttachmentPath("uploads/attachments", safeFilename)
	if err == nil {
		if fi, statErr := os.Stat(legacyPath); statErr == nil && !fi.IsDir() {
			if financeAccess || !isTransactionAttachment(c, safeFilename) {
				serveAttachmentFile(c, legacyPath)
				return
			}
		}
	}

	util.CallErrorNotFound(c, util.APIErrorParams{
		Msg: "Attachment not found",
		Err: fmt.Errorf("file %s does not exist", safeFilename),
	})
}

// canReadFinanceAttachments reports whether the caller may download
// transaction receipts: Admin, Front Desk (takes payments) and Back Office.
func canReadFinanceAttachments(c *gin.Context) bool {
	roleID, ok := middleware.GetRoleID(c)
	return ok && (roleID == model.RoleAdmin || roleID == model.RoleFrontDesk || roleID == model.RoleBackOffice)
}

// isTransactionAttachment reports whether a transaction references filename.
// It fails closed: when the check cannot run the file is treated as a receipt.
func isTransactionAttachment(c *gin.Context, filename string) bool {
	db := middleware.GetDB(c)
	if db == nil {
		return true
	}
	escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(filename)
	pattern := fmt.Sprintf("%%%s%%", escaped)
	var count int64
	if err := db.Model(&model.Transaction{}).
		Where("attachment_path LIKE ? ESCAPE '!'", pattern).
		Count(&count).Error; err != nil {
		return true
	}
	return count > 0
}
