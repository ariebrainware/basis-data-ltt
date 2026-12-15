package endpoint

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ariebrainware/basis-data-ltt/middleware"
	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateTransaction_AllowsNewPaymentStatuses(t *testing.T) {
	r, db := setupEndpointTest(t)

	patient := model.Patient{
		FullName:    "Patient Update",
		PatientCode: "TP007",
		Email:       "transaction-patient-update@example.com",
	}
	assert.NoError(t, db.Create(&patient).Error)

	therapist := model.Therapist{
		FullName: "Therapist Update",
		NIK:      "NIK-TRX-007",
		Email:    "transaction-therapist-update@example.com",
	}
	assert.NoError(t, db.Create(&therapist).Error)

	treatment := model.Treatment{
		TreatmentDate: "2026-04-16",
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Update issue",
		Treatment:     "Update therapy",
		Remarks:       "Update session",
		NextVisit:     "2026-04-23",
	}
	assert.NoError(t, db.Create(&treatment).Error)

	transaction := model.Transaction{
		TreatmentID:   treatment.ID,
		TherapistID:   therapist.ID,
		Amount:        180000,
		Remarks:       "Initial status",
		PaymentMethod: "cash",
		PaymentStatus: "unpaid",
	}
	assert.NoError(t, db.Create(&transaction).Error)

	w, response, err := doRequestWithHandler(r, requestSpec{
		method:       http.MethodPatch,
		registerPath: "/transaction/:id",
		requestPath:  "/transaction/" + strconv.FormatUint(uint64(transaction.ID), 10),
		handler:      UpdateTransaction,
		body: map[string]interface{}{
			"payment_status": "paid",
		},
	})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, response["success"].(bool))

	updated := response["data"].(map[string]interface{})
	assert.Equal(t, "paid", updated["payment_status"])
}

func TestUpdateTransaction_ValidatesPaymentFields(t *testing.T) {
	r, db := setupEndpointTest(t)
	r.PATCH("/transaction/:id", UpdateTransaction)

	patient := model.Patient{
		FullName:    "Patient Update Validation",
		PatientCode: "TP007V",
		Email:       "transaction-patient-update-validation@example.com",
	}
	assert.NoError(t, db.Create(&patient).Error)

	therapist := model.Therapist{
		FullName: "Therapist Update Validation",
		NIK:      "NIK-TRX-007V",
		Email:    "transaction-therapist-update-validation@example.com",
	}
	assert.NoError(t, db.Create(&therapist).Error)

	treatment := model.Treatment{
		TreatmentDate: "2026-04-16",
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Validation issue",
		Treatment:     "Validation therapy",
		Remarks:       "Validation session",
		NextVisit:     "2026-04-23",
	}
	assert.NoError(t, db.Create(&treatment).Error)

	transaction := model.Transaction{
		TreatmentID:   treatment.ID,
		TherapistID:   therapist.ID,
		Amount:        180000,
		Remarks:       "Initial status",
		PaymentMethod: "cash",
		PaymentStatus: "unpaid",
	}
	assert.NoError(t, db.Create(&transaction).Error)

	// 1. Verify valid payment methods are accepted
	for _, validMethod := range []string{"cash", "transfer_or_qris", "debit"} {
		w, response, err := performRequest(r, requestSpec{
			method:       http.MethodPatch,
			registerPath: "/transaction/:id",
			requestPath:  "/transaction/" + strconv.FormatUint(uint64(transaction.ID), 10),
			body: map[string]interface{}{
				"payment_method": validMethod,
			},
		})
		assert.NoError(t, err)
		assert.Equal(t, http.StatusOK, w.Code)
		assert.True(t, response["success"].(bool))
		updated := response["data"].(map[string]interface{})
		assert.Equal(t, validMethod, updated["payment_method"])
	}

	// 2. Verify invalid payment method is rejected
	w, _, err := performRequest(r, requestSpec{
		method:       http.MethodPatch,
		registerPath: "/transaction/:id",
		requestPath:  "/transaction/" + strconv.FormatUint(uint64(transaction.ID), 10),
		body: map[string]interface{}{
			"payment_method": "credit_card",
		},
	})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	// 3. Verify invalid payment status is rejected
	w, _, err = performRequest(r, requestSpec{
		method:       http.MethodPatch,
		registerPath: "/transaction/:id",
		requestPath:  "/transaction/" + strconv.FormatUint(uint64(transaction.ID), 10),
		body: map[string]interface{}{
			"payment_status": "partially_paid",
		},
	})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestUpdateTransaction_RecalculatesAmountAndDeductsItemStock(t *testing.T) {
	r, db := setupEndpointTest(t)

	patient := model.Patient{
		FullName:    "Patient Item Update",
		PatientCode: "TP008",
		Email:       "transaction-patient-item-update@example.com",
	}
	assert.NoError(t, db.Create(&patient).Error)

	therapist := model.Therapist{
		FullName: "Therapist Item Update",
		NIK:      "NIK-TRX-008",
		Email:    "transaction-therapist-item-update@example.com",
	}
	assert.NoError(t, db.Create(&therapist).Error)

	assert.NoError(t, db.Create(&model.Pricing{TherapistID: therapist.ID, Price: 175000}).Error)

	itemOne := model.Item{Name: "Bandage", Quantity: 10, Price: 15000}
	assert.NoError(t, db.Create(&itemOne).Error)

	itemTwo := model.Item{Name: "Saline", Quantity: 8, Price: 25000}
	assert.NoError(t, db.Create(&itemTwo).Error)

	treatment := model.Treatment{
		TreatmentDate: "2026-04-18",
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Item update issue",
		Treatment:     "Item update therapy",
		Remarks:       "Item update session",
		NextVisit:     "2026-04-25",
	}
	assert.NoError(t, db.Create(&treatment).Error)

	transaction := model.Transaction{
		TreatmentID:   treatment.ID,
		TherapistID:   therapist.ID,
		Amount:        175000,
		Remarks:       "Initial amount",
		PaymentMethod: "cash",
		PaymentStatus: "unpaid",
	}
	assert.NoError(t, db.Create(&transaction).Error)

	w, response, err := doRequestWithHandler(r, requestSpec{
		method:       http.MethodPatch,
		registerPath: "/transaction/:id",
		requestPath:  "/transaction/" + strconv.FormatUint(uint64(transaction.ID), 10),
		handler:      UpdateTransaction,
		body: map[string]interface{}{
			"items": []map[string]interface{}{
				{"item_id": itemOne.ID, "quantity": 2},
				{"item_id": itemTwo.ID, "quantity": 3},
			},
		},
	})
	assert.NoError(t, err)
	if w.Code != http.StatusOK {
		t.Logf("Response: %+v", response)
	}
	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, response["success"].(bool))

	updated := response["data"].(map[string]interface{})
	assert.Equal(t, float64(280000), updated["amount"])

	// Verify items are returned in the response
	itemsResp, ok := updated["items"].([]interface{})
	assert.True(t, ok)
	assert.Len(t, itemsResp, 2)

	var refreshedItemOne model.Item
	assert.NoError(t, db.First(&refreshedItemOne, itemOne.ID).Error)
	assert.Equal(t, 8, refreshedItemOne.Quantity)

	var refreshedItemTwo model.Item
	assert.NoError(t, db.First(&refreshedItemTwo, itemTwo.ID).Error)
	assert.Equal(t, 5, refreshedItemTwo.Quantity)

	// Verify items are stored in the database
	var dbTransaction model.Transaction
	assert.NoError(t, db.First(&dbTransaction, transaction.ID).Error)
	assert.Len(t, dbTransaction.Items, 2)
	assert.Equal(t, itemOne.ID, dbTransaction.Items[0].ItemID)
	assert.Equal(t, 2, dbTransaction.Items[0].Quantity)
	assert.Equal(t, itemTwo.ID, dbTransaction.Items[1].ItemID)
	assert.Equal(t, 3, dbTransaction.Items[1].Quantity)

	// Update transaction items AGAIN (should refund old item stock and deduct new items)
	w2, response2, err := performRequest(r, requestSpec{
		method:      http.MethodPatch,
		requestPath: "/transaction/" + strconv.FormatUint(uint64(transaction.ID), 10),
		body: map[string]interface{}{
			"items": []map[string]interface{}{
				{"item_id": itemOne.ID, "quantity": 1}, // was 2, so 1 should be refunded (stock goes from 8 to 9)
				// itemTwo is removed, so its stock should be fully refunded (from 5 to 8)
			},
		},
	})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, w2.Code)
	assert.True(t, response2["success"].(bool))

	updated2 := response2["data"].(map[string]interface{})
	assert.Equal(t, float64(175000+15000), updated2["amount"]) // base price (175000) + 1 * 15000 = 190000

	assert.NoError(t, db.First(&refreshedItemOne, itemOne.ID).Error)
	assert.Equal(t, 9, refreshedItemOne.Quantity)

	assert.NoError(t, db.First(&refreshedItemTwo, itemTwo.ID).Error)
	assert.Equal(t, 8, refreshedItemTwo.Quantity)

	assert.NoError(t, db.First(&dbTransaction, transaction.ID).Error)
	assert.Len(t, dbTransaction.Items, 1)
	assert.Equal(t, itemOne.ID, dbTransaction.Items[0].ItemID)
	assert.Equal(t, 1, dbTransaction.Items[0].Quantity)
}

func TestListTransactions_ReturnsPatientName(t *testing.T) {
	r, db := setupEndpointTest(t)
	now := time.Now()

	patient := model.Patient{
		FullName:    "Patient Alpha",
		PatientCode: "TP001",
		Email:       "transaction-patient@example.com",
	}
	assert.NoError(t, db.Create(&patient).Error)

	therapist := model.Therapist{
		FullName: "Therapist Alpha",
		NIK:      "NIK-TRX-001",
		Email:    "transaction-therapist@example.com",
	}
	assert.NoError(t, db.Create(&therapist).Error)

	treatment := model.Treatment{
		TreatmentDate: now.Format("2006-01-02"),
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Headache",
		Treatment:     "Massage",
		Remarks:       "Initial session",
		NextVisit:     now.AddDate(0, 0, 7).Format("2006-01-02"),
	}
	assert.NoError(t, db.Create(&treatment).Error)

	transaction := model.Transaction{
		TreatmentID:   treatment.ID,
		TherapistID:   therapist.ID,
		Amount:        125000,
		Remarks:       "Paid in cash",
		PaymentMethod: "cash",
		PaymentStatus: "paid",
	}
	assert.NoError(t, db.Create(&transaction).Error)

	w, response, err := doRequestWithHandler(r, requestSpec{
		method:       http.MethodGet,
		registerPath: "/transaction",
		requestPath:  "/transaction",
		handler:      ListTransactions,
	})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, response["success"].(bool))

	data := response["data"].(map[string]interface{})
	transactions := data["transactions"].([]interface{})
	assert.Len(t, transactions, 1)

	first := transactions[0].(map[string]interface{})
	assert.Equal(t, "Patient Alpha", first["patient_name"])
	assert.Equal(t, now.Format("2006-01-02"), first["treatment_date"])
	assert.Equal(t, "Therapist Alpha", first["therapist_name"])

	// Verify summary is present
	summary := data["summary"].(map[string]interface{})
	assert.NotNil(t, summary)
	assert.Equal(t, float64(125000), summary["total_amount"]) // Should be the amount we created today

	paymentStatusCounts := summary["payment_status_counts"].(map[string]interface{})
	assert.Equal(t, float64(1), paymentStatusCounts["paid"]) // Created transaction is paid

	therapistPatientCounts := summary["therapist_patient_counts"].([]interface{})
	assert.Greater(t, len(therapistPatientCounts), 0)
}

func TestListTransactions_WithDateFilter(t *testing.T) {
	r, db := setupEndpointTest(t)
	now := time.Now()

	patient := model.Patient{
		FullName:    "Patient Beta",
		PatientCode: "TP002",
		Email:       "transaction-patient-beta@example.com",
	}
	assert.NoError(t, db.Create(&patient).Error)

	therapist := model.Therapist{
		FullName: "Therapist Beta",
		NIK:      "NIK-TRX-002",
		Email:    "transaction-therapist-beta@example.com",
	}
	assert.NoError(t, db.Create(&therapist).Error)

	today := now.Format("2006-01-02")
	otherDate := now.AddDate(0, 0, -1).Format("2006-01-02")

	todayTreatment := model.Treatment{
		TreatmentDate: today,
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Neck pain",
		Treatment:     "Therapy A",
		Remarks:       "Today session",
		NextVisit:     now.AddDate(0, 0, 7).Format("2006-01-02"),
	}
	assert.NoError(t, db.Create(&todayTreatment).Error)

	oldTreatment := model.Treatment{
		TreatmentDate: otherDate,
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Back pain",
		Treatment:     "Therapy B",
		Remarks:       "Old session",
		NextVisit:     now.AddDate(0, 0, 8).Format("2006-01-02"),
	}
	assert.NoError(t, db.Create(&oldTreatment).Error)

	assert.NoError(t, db.Create(&model.Transaction{
		TreatmentID:   todayTreatment.ID,
		TherapistID:   therapist.ID,
		Amount:        100000,
		PaymentMethod: "cash",
		PaymentStatus: "paid",
	}).Error)

	assert.NoError(t, db.Create(&model.Transaction{
		TreatmentID:   oldTreatment.ID,
		TherapistID:   therapist.ID,
		Amount:        200000,
		PaymentMethod: "cash",
		PaymentStatus: "unpaid",
	}).Error)

	w, response, err := doRequestWithHandler(r, requestSpec{
		method:       http.MethodGet,
		registerPath: "/transaction",
		requestPath:  "/transaction?treatment_date=" + today,
		handler:      ListTransactions,
	})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, response["success"].(bool))

	data := response["data"].(map[string]interface{})
	transactions := data["transactions"].([]interface{})
	assert.Len(t, transactions, 1)

	first := transactions[0].(map[string]interface{})
	assert.Equal(t, today, first["treatment_date"])
	assert.Equal(t, float64(100000), first["amount"])

	summary := data["summary"].(map[string]interface{})
	assert.Equal(t, float64(100000), summary["total_amount"])

	paymentStatusCounts := summary["payment_status_counts"].(map[string]interface{})
	assert.Equal(t, float64(1), paymentStatusCounts["paid"])
	assert.Equal(t, float64(0), paymentStatusCounts["unpaid"])

	therapistPatientCounts := summary["therapist_patient_counts"].([]interface{})
	assert.Len(t, therapistPatientCounts, 1)
	firstTherapist := therapistPatientCounts[0].(map[string]interface{})
	assert.Equal(t, "Therapist Beta", firstTherapist["therapist_name"])
	assert.Equal(t, float64(1), firstTherapist["patient_count"])
}

func TestListTransactions_WithoutDateFilterSummaryMatchesReturnedScope(t *testing.T) {
	r, db := setupEndpointTest(t)

	patient := model.Patient{
		FullName:    "Patient Epsilon",
		PatientCode: "TP006",
		Email:       "transaction-patient-epsilon@example.com",
	}
	assert.NoError(t, db.Create(&patient).Error)

	therapist := model.Therapist{
		FullName: "Therapist Epsilon",
		NIK:      "NIK-TRX-006",
		Email:    "transaction-therapist-epsilon@example.com",
	}
	assert.NoError(t, db.Create(&therapist).Error)

	treatmentOne := model.Treatment{
		TreatmentDate: "2026-04-14",
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Issue one",
		Treatment:     "Therapy one",
		Remarks:       "First",
		NextVisit:     "2026-04-20",
	}
	assert.NoError(t, db.Create(&treatmentOne).Error)

	treatmentTwo := model.Treatment{
		TreatmentDate: "2026-04-15",
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Issue two",
		Treatment:     "Therapy two",
		Remarks:       "Second",
		NextVisit:     "2026-04-21",
	}
	assert.NoError(t, db.Create(&treatmentTwo).Error)

	assert.NoError(t, db.Create(&model.Transaction{
		TreatmentID:   treatmentOne.ID,
		TherapistID:   therapist.ID,
		Amount:        100000,
		PaymentMethod: "cash",
		PaymentStatus: "paid",
	}).Error)
	assert.NoError(t, db.Create(&model.Transaction{
		TreatmentID:   treatmentTwo.ID,
		TherapistID:   therapist.ID,
		Amount:        200000,
		PaymentMethod: "cash",
		PaymentStatus: "unpaid",
	}).Error)

	w, response, err := doRequestWithHandler(r, requestSpec{
		method:       http.MethodGet,
		registerPath: "/transaction",
		requestPath:  "/transaction",
		handler:      ListTransactions,
	})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, response["success"].(bool))

	data := response["data"].(map[string]interface{})
	transactions := data["transactions"].([]interface{})
	assert.Len(t, transactions, 2)

	summary := data["summary"].(map[string]interface{})
	assert.Equal(t, float64(300000), summary["total_amount"])
}

func TestListTransactions_WithTreatmentDateAndISODate(t *testing.T) {
	r, db := setupEndpointTest(t)

	patient := model.Patient{
		FullName:    "Patient Gamma",
		PatientCode: "TP003",
		Email:       "transaction-patient-gamma@example.com",
	}
	assert.NoError(t, db.Create(&patient).Error)

	therapist := model.Therapist{
		FullName: "Therapist Gamma",
		NIK:      "NIK-TRX-003",
		Email:    "transaction-therapist-gamma@example.com",
	}
	assert.NoError(t, db.Create(&therapist).Error)

	selectedDate := "2026-04-10"
	otherDate := "2026-04-09"

	selectedTreatment := model.Treatment{
		TreatmentDate: selectedDate,
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Shoulder pain",
		Treatment:     "Therapy C",
		Remarks:       "Selected date",
		NextVisit:     "2026-04-17",
	}
	assert.NoError(t, db.Create(&selectedTreatment).Error)

	otherTreatment := model.Treatment{
		TreatmentDate: otherDate,
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Knee pain",
		Treatment:     "Therapy D",
		Remarks:       "Other date",
		NextVisit:     "2026-04-16",
	}
	assert.NoError(t, db.Create(&otherTreatment).Error)

	assert.NoError(t, db.Create(&model.Transaction{
		TreatmentID:   selectedTreatment.ID,
		TherapistID:   therapist.ID,
		Amount:        150000,
		PaymentMethod: "cash",
		PaymentStatus: "paid",
	}).Error)

	assert.NoError(t, db.Create(&model.Transaction{
		TreatmentID:   otherTreatment.ID,
		TherapistID:   therapist.ID,
		Amount:        250000,
		PaymentMethod: "cash",
		PaymentStatus: "unpaid",
	}).Error)

	w, response, err := doRequestWithHandler(r, requestSpec{
		method:       http.MethodGet,
		registerPath: "/transaction",
		requestPath:  "/transaction?treatment_date=2026-04-10T00:00:00.000Z",
		handler:      ListTransactions,
	})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, response["success"].(bool))

	data := response["data"].(map[string]interface{})
	transactions := data["transactions"].([]interface{})
	assert.Len(t, transactions, 1)

	first := transactions[0].(map[string]interface{})
	assert.Equal(t, selectedDate, first["treatment_date"])
	assert.Equal(t, float64(150000), first["amount"])
}

func TestListTransactions_WithTreatmentDateAlias(t *testing.T) {
	r, db := setupEndpointTest(t)

	patient := model.Patient{
		FullName:    "Patient Delta",
		PatientCode: "TP004",
		Email:       "transaction-patient-delta@example.com",
	}
	assert.NoError(t, db.Create(&patient).Error)

	therapist := model.Therapist{
		FullName: "Therapist Delta",
		NIK:      "NIK-TRX-004",
		Email:    "transaction-therapist-delta@example.com",
	}
	assert.NoError(t, db.Create(&therapist).Error)

	targetDate := "2026-04-13"
	nonTargetDate := "2026-04-04"

	t1 := model.Treatment{
		TreatmentDate: targetDate,
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Target issue",
		Treatment:     "Target therapy",
		Remarks:       "Target",
		NextVisit:     "2026-04-20",
	}
	assert.NoError(t, db.Create(&t1).Error)

	t2 := model.Treatment{
		TreatmentDate: nonTargetDate,
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Other issue",
		Treatment:     "Other therapy",
		Remarks:       "Other",
		NextVisit:     "2026-04-21",
	}
	assert.NoError(t, db.Create(&t2).Error)

	assert.NoError(t, db.Create(&model.Transaction{TreatmentID: t1.ID, TherapistID: therapist.ID, Amount: 110000, PaymentMethod: "cash", PaymentStatus: "paid"}).Error)
	assert.NoError(t, db.Create(&model.Transaction{TreatmentID: t2.ID, TherapistID: therapist.ID, Amount: 210000, PaymentMethod: "cash", PaymentStatus: "paid"}).Error)

	w, response, err := doRequestWithHandler(r, requestSpec{
		method:       http.MethodGet,
		registerPath: "/transaction",
		requestPath:  "/transaction?treatment_date=" + targetDate,
		handler:      ListTransactions,
	})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, response["success"].(bool))

	data := response["data"].(map[string]interface{})
	transactions := data["transactions"].([]interface{})
	assert.Len(t, transactions, 1)

	first := transactions[0].(map[string]interface{})
	assert.Equal(t, targetDate, first["treatment_date"])
	assert.Equal(t, float64(110000), first["amount"])
}

func TestListTransactions_WithDateRange(t *testing.T) {
	r, db := setupEndpointTest(t)

	patient := model.Patient{
		FullName:    "Patient Range",
		PatientCode: "TP005",
		Email:       "transaction-patient-range@example.com",
	}
	assert.NoError(t, db.Create(&patient).Error)

	therapist := model.Therapist{
		FullName: "Therapist Range",
		NIK:      "NIK-TRX-005",
		Email:    "transaction-therapist-range@example.com",
	}
	assert.NoError(t, db.Create(&therapist).Error)

	dateOne := "2026-04-01"
	dateTwo := "2026-04-02"
	dateThree := "2026-04-04"

	treatmentOne := model.Treatment{
		TreatmentDate: dateOne,
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "First issue",
		Treatment:     "Range therapy 1",
		Remarks:       "First range day",
		NextVisit:     "2026-04-08",
	}
	assert.NoError(t, db.Create(&treatmentOne).Error)

	treatmentTwo := model.Treatment{
		TreatmentDate: dateTwo,
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Second issue",
		Treatment:     "Range therapy 2",
		Remarks:       "Second range day",
		NextVisit:     "2026-04-09",
	}
	assert.NoError(t, db.Create(&treatmentTwo).Error)

	treatmentThree := model.Treatment{
		TreatmentDate: dateThree,
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Outside issue",
		Treatment:     "Outside therapy",
		Remarks:       "Outside range",
		NextVisit:     "2026-04-10",
	}
	assert.NoError(t, db.Create(&treatmentThree).Error)

	assert.NoError(t, db.Create(&model.Transaction{
		TreatmentID:   treatmentOne.ID,
		TherapistID:   therapist.ID,
		Amount:        100000,
		PaymentMethod: "cash",
		PaymentStatus: "paid",
	}).Error)
	assert.NoError(t, db.Create(&model.Transaction{
		TreatmentID:   treatmentTwo.ID,
		TherapistID:   therapist.ID,
		Amount:        200000,
		PaymentMethod: "cash",
		PaymentStatus: "partial",
	}).Error)
	assert.NoError(t, db.Create(&model.Transaction{
		TreatmentID:   treatmentThree.ID,
		TherapistID:   therapist.ID,
		Amount:        300000,
		PaymentMethod: "cash",
		PaymentStatus: "unpaid",
	}).Error)

	w, response, err := doRequestWithHandler(r, requestSpec{
		method:       http.MethodGet,
		registerPath: "/transaction",
		requestPath:  "/transaction?start_date=2026-04-01&end_date=2026-04-02",
		handler:      ListTransactions,
	})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, response["success"].(bool))

	data := response["data"].(map[string]interface{})
	transactions := data["transactions"].([]interface{})
	assert.Len(t, transactions, 2)

	first := transactions[0].(map[string]interface{})
	second := transactions[1].(map[string]interface{})
	assert.Equal(t, dateTwo, first["treatment_date"])
	assert.Equal(t, dateOne, second["treatment_date"])

	summary := data["summary"].(map[string]interface{})
	assert.Equal(t, float64(300000), summary["total_amount"])

	paymentStatusCounts := summary["payment_status_counts"].(map[string]interface{})
	assert.Equal(t, float64(1), paymentStatusCounts["paid"])
	assert.Equal(t, float64(1), paymentStatusCounts["partial"])
	assert.Equal(t, float64(0), paymentStatusCounts["unpaid"])
}

func TestUpdateTransaction_AttachmentPath(t *testing.T) {
	r, db := setupEndpointTest(t)

	patient := model.Patient{
		FullName:    "Patient Attachment",
		PatientCode: "PAT01",
		Email:       "patient-attachment@example.com",
	}
	assert.NoError(t, db.Create(&patient).Error)

	therapist := model.Therapist{
		FullName: "Therapist Attachment",
		NIK:      "NIK-ATTACH-001",
		Email:    "therapist-attachment@example.com",
	}
	assert.NoError(t, db.Create(&therapist).Error)

	treatment := model.Treatment{
		TreatmentDate: "2026-04-16",
		PatientCode:   patient.PatientCode,
		TherapistID:   therapist.ID,
		Issues:        "Knee pain",
		Treatment:     "Physiotherapy",
		Remarks:       "Session 1",
		NextVisit:     "2026-04-23",
	}
	assert.NoError(t, db.Create(&treatment).Error)

	transaction := model.Transaction{
		TreatmentID:   treatment.ID,
		TherapistID:   therapist.ID,
		Amount:        200000,
		Remarks:       "Initial remarks",
		PaymentMethod: "cash",
		PaymentStatus: "unpaid",
	}
	assert.NoError(t, db.Create(&transaction).Error)

	attachmentPath := "uploads/attachments/172468112_receipt.pdf"
	w, response, err := doRequestWithHandler(r, requestSpec{
		method:       http.MethodPatch,
		registerPath: "/transaction/:id",
		requestPath:  "/transaction/" + strconv.FormatUint(uint64(transaction.ID), 10),
		handler:      UpdateTransaction,
		body: map[string]interface{}{
			"attachment_path": attachmentPath,
		},
	})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, response["success"].(bool))

	updated := response["data"].(map[string]interface{})
	assert.Equal(t, attachmentPath, updated["attachment_path"])

	var dbTx model.Transaction
	assert.NoError(t, db.First(&dbTx, transaction.ID).Error)
	assert.Equal(t, attachmentPath, dbTx.AttachmentPath)
}

func performMultipartUpload(r *gin.Engine, fieldName, filename string, content []byte) (*httptest.ResponseRecorder, map[string]interface{}, error) {
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	if fieldName != "" {
		part, err := writer.CreateFormFile(fieldName, filename)
		if err != nil {
			return nil, nil, err
		}
		if _, err := part.Write(content); err != nil {
			return nil, nil, err
		}
	}

	if err := writer.Close(); err != nil {
		return nil, nil, err
	}

	req := httptest.NewRequest(http.MethodPost, "/transaction/upload", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	var response map[string]interface{}
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			return w, nil, err
		}
	}
	return w, response, nil
}

func TestUploadTransactionAttachment_ValidFormats(t *testing.T) {
	r, _ := setupEndpointTest(t)
	r.POST("/transaction/upload", UploadTransactionAttachment)

	testCases := []struct {
		name     string
		filename string
		content  []byte
	}{
		{
			name:     "PDF file",
			filename: "receipt.pdf",
			content:  []byte("%PDF-1.4 test pdf file content"),
		},
		{
			name:     "PNG image",
			filename: "receipt.png",
			content:  []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15c4"),
		},
		{
			name:     "JPEG image (jpg)",
			filename: "receipt.jpg",
			content:  []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x01\x00`\x00`\x00\x00\xff\xdb"),
		},
		{
			name:     "JPEG image (jpeg)",
			filename: "receipt.jpeg",
			content:  []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x01\x00`\x00`\x00\x00\xff\xdb"),
		},
		{
			name:     "HEIC image (heic)",
			filename: "receipt.heic",
			content:  []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w, response, err := performMultipartUpload(r, "file", tc.filename, tc.content)
			assert.NoError(t, err)
			assert.Equal(t, http.StatusOK, w.Code)
			data := response["data"].(map[string]interface{})
			filePath, ok := data["file_path"].(string)
			assert.True(t, ok)
			assert.True(t, strings.HasPrefix(filePath, "storage/attachments/"))
			assert.True(t, strings.HasSuffix(filePath, tc.filename))

			// Cleanup created test file
			defer os.Remove(filePath)
		})
	}
}

func TestUploadTransactionAttachment_Exceeds5MBLimit(t *testing.T) {
	r, _ := setupEndpointTest(t)
	r.POST("/transaction/upload", UploadTransactionAttachment)

	// Create content exceeding 5MB (5MB + 1024 bytes)
	largeContent := make([]byte, 5*1024*1024+1024)
	copy(largeContent, []byte("%PDF-1.4"))

	w, response, err := performMultipartUpload(r, "file", "large.pdf", largeContent)
	assert.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.False(t, response["success"].(bool))
	assert.Contains(t, response["msg"].(string), "5MB limit")
}

func TestUploadTransactionAttachment_InvalidFileType(t *testing.T) {
	r, _ := setupEndpointTest(t)
	r.POST("/transaction/upload", UploadTransactionAttachment)

	invalidFiles := []struct {
		name     string
		filename string
		content  []byte
	}{
		{name: "Executable", filename: "virus.exe", content: []byte("MZ\x90\x00")},
		{name: "Shell script", filename: "script.sh", content: []byte("#!/bin/bash\necho bad")},
		{name: "Text file", filename: "notes.txt", content: []byte("Just some plain text")},
		{name: "Fake PDF content", filename: "receipt.pdf", content: []byte("not really a pdf")},
	}

	for _, tc := range invalidFiles {
		t.Run(tc.name, func(t *testing.T) {
			w, response, err := performMultipartUpload(r, "file", tc.filename, tc.content)
			assert.NoError(t, err)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.False(t, response["success"].(bool))
			assert.Contains(t, response["msg"].(string), "Allowed types: pdf, jpeg, png, heic")
		})
	}

}

func TestUploadTransactionAttachment_RejectsEmptyFile(t *testing.T) {
	r, _ := setupEndpointTest(t)
	r.POST("/transaction/upload", UploadTransactionAttachment)

	w, response, err := performMultipartUpload(r, "file", "receipt.png", []byte{})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.False(t, response["success"].(bool))
	assert.Contains(t, response["msg"].(string), "Empty files are not allowed")
}

func TestUploadTransactionAttachment_NoFile(t *testing.T) {
	r, _ := setupEndpointTest(t)
	r.POST("/transaction/upload", UploadTransactionAttachment)

	w, response, err := performMultipartUpload(r, "", "", nil)
	assert.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.False(t, response["success"].(bool))
	assert.Contains(t, response["msg"].(string), "No file was uploaded")
}

func TestDownloadTransactionAttachment_Success(t *testing.T) {
	r, _ := setupEndpointTest(t)
	r.GET("/transaction/attachment/:filename", asRole(model.RoleAdmin), DownloadTransactionAttachment)

	// Test storage/attachments
	dir := "storage/attachments"
	require.NoError(t, os.MkdirAll(dir, 0755))
	testFilename := fmt.Sprintf("test_%d.pdf", time.Now().UnixNano())
	testFilePath := filepath.Join(dir, testFilename)
	testContent := []byte("%PDF-1.4 secure receipt content")
	require.NoError(t, os.WriteFile(testFilePath, testContent, 0644))
	defer os.Remove(testFilePath)

	req, _ := http.NewRequest(http.MethodGet, "/transaction/attachment/"+testFilename, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, testContent, w.Body.Bytes())
}

func TestDownloadTransactionAttachment_LegacyFallback(t *testing.T) {
	r, _ := setupEndpointTest(t)
	r.GET("/transaction/attachment/:filename", asRole(model.RoleAdmin), DownloadTransactionAttachment)

	// Test fallback to uploads/attachments
	dir := "uploads/attachments"
	require.NoError(t, os.MkdirAll(dir, 0755))
	testFilename := fmt.Sprintf("legacy_%d.pdf", time.Now().UnixNano())
	testFilePath := filepath.Join(dir, testFilename)
	testContent := []byte("%PDF-1.4 legacy receipt content")
	require.NoError(t, os.WriteFile(testFilePath, testContent, 0644))
	defer os.Remove(testFilePath)

	req, _ := http.NewRequest(http.MethodGet, "/transaction/attachment/"+testFilename, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, testContent, w.Body.Bytes())
}

func TestDownloadTransactionAttachment_PathTraversalProtection(t *testing.T) {
	r, _ := setupEndpointTest(t)
	r.GET("/transaction/attachment/:filename", asRole(model.RoleAdmin), DownloadTransactionAttachment)

	maliciousFilenames := []string{
		"../main.go",
		"..%2Fmain.go",
		"..\\main.go",
		"sub/file.pdf",
	}

	for _, badFilename := range maliciousFilenames {
		t.Run(badFilename, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodGet, "/transaction/attachment/"+badFilename, nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			assert.True(t, w.Code == http.StatusBadRequest || w.Code == http.StatusNotFound)
		})
	}
}

func TestDownloadTransactionAttachment_NotFound(t *testing.T) {
	r, _ := setupEndpointTest(t)
	r.GET("/transaction/attachment/:filename", asRole(model.RoleAdmin), DownloadTransactionAttachment)

	req, _ := http.NewRequest(http.MethodGet, "/transaction/attachment/non_existent_file.pdf", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
	var resp map[string]interface{}
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	assert.NoError(t, err)
	assert.False(t, resp["success"].(bool))
	assert.Equal(t, "Attachment not found", resp["msg"])
}

func TestDownloadTransactionAttachment_ImageContentTypeAndAliases(t *testing.T) {
	r, _ := setupEndpointTest(t)
	r.GET("/transaction/attachment/:filename", asRole(model.RoleAdmin), DownloadTransactionAttachment)
	r.GET("/storage/attachments/:filename", asRole(model.RoleAdmin), DownloadTransactionAttachment)
	r.GET("/uploads/attachments/:filename", asRole(model.RoleAdmin), DownloadTransactionAttachment)

	dir := "storage/attachments"
	require.NoError(t, os.MkdirAll(dir, 0755))
	testFilename := fmt.Sprintf("preview_%d.png", time.Now().UnixNano())
	testFilePath := filepath.Join(dir, testFilename)
	pngContent := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15c4")
	require.NoError(t, os.WriteFile(testFilePath, pngContent, 0644))
	defer os.Remove(testFilePath)

	endpoints := []string{
		"/transaction/attachment/" + testFilename,
		"/storage/attachments/" + testFilename,
		"/uploads/attachments/" + testFilename,
	}

	for _, path := range endpoints {
		t.Run(path, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodGet, path, nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			assert.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, pngContent, w.Body.Bytes())
			assert.Contains(t, w.Header().Get("Content-Type"), "image/png")
		})
	}
}

// asRole stands in for the auth middleware by putting a role in the context.
func asRole(roleID uint32) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(middleware.RoleIDKey, roleID)
		c.Next()
	}
}

func writeAttachment(t *testing.T, dir, prefix string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0755))
	name := fmt.Sprintf("%s_%d.pdf", prefix, time.Now().UnixNano())
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte("%PDF-1.4 "+prefix), 0644))
	t.Cleanup(func() { _ = os.Remove(path) })
	return name
}

// Every alias reaches the same handler, so a therapist must not get a
// receipt by asking for it through a clinical route. Front Desk takes
// payments and may read receipts.
func TestDownloadAttachment_TherapistCannotReadReceipts(t *testing.T) {
	r, db := setupEndpointTest(t)
	r.GET("/patient/attachment/:filename", asRole(model.RoleTherapist), DownloadTransactionAttachment)
	r.GET("/transaction/attachment/:filename", asRole(model.RoleFrontDesk), DownloadTransactionAttachment)

	receipt := writeAttachment(t, "storage/attachments", "receipt")
	legacyReceipt := writeAttachment(t, "uploads/attachments", "legacy_receipt")
	require.NoError(t, db.Create(&model.Transaction{
		Amount:         1000,
		PaymentMethod:  "cash",
		PaymentStatus:  "paid",
		AttachmentPath: "uploads/attachments/" + legacyReceipt,
	}).Error)
	clinical := writeAttachment(t, "uploads/attachments", "clinical")

	get := func(path string) int {
		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodGet, path, nil)
		r.ServeHTTP(w, req)
		return w.Code
	}

	assert.Equal(t, http.StatusNotFound, get("/patient/attachment/"+receipt))
	assert.Equal(t, http.StatusNotFound, get("/patient/attachment/"+legacyReceipt))
	assert.Equal(t, http.StatusOK, get("/patient/attachment/"+clinical))

	assert.Equal(t, http.StatusOK, get("/transaction/attachment/"+receipt))
	assert.Equal(t, http.StatusOK, get("/transaction/attachment/"+legacyReceipt))
}

func TestListTransactions_NightSessionBonus(t *testing.T) {
	r, db := setupEndpointTest(t)

	patient := model.Patient{FullName: "Patient Night", PatientCode: "TPN01", Email: "night-patient@example.com"}
	assert.NoError(t, db.Create(&patient).Error)

	nightShift := true
	nightTherapist := model.Therapist{FullName: "Night Therapist", NIK: "NIK-NIGHT-1", Email: "night-1@example.com", NightShift: &nightShift}
	dayTherapist := model.Therapist{FullName: "Day Therapist", NIK: "NIK-NIGHT-2", Email: "night-2@example.com"}
	assert.NoError(t, db.Create(&nightTherapist).Error)
	assert.NoError(t, db.Create(&dayTherapist).Error)

	create := func(therapistID uint, date string) {
		tr := model.Treatment{TreatmentDate: date, PatientCode: patient.PatientCode, TherapistID: therapistID, Issues: "x", Treatment: "y", NextVisit: "2026-03-20"}
		assert.NoError(t, db.Create(&tr).Error)
		assert.NoError(t, db.Create(&model.Transaction{TreatmentID: tr.ID, TherapistID: therapistID, Amount: 100000, PaymentStatus: "paid"}).Error)
	}
	create(nightTherapist.ID, "2026-03-10 18:00") // night session, eligible
	create(nightTherapist.ID, "2026-03-10 10:00") // day session
	create(dayTherapist.ID, "2026-03-10 19:00")   // night time, but not on the night shift

	w, response, err := doRequestWithHandler(r, requestSpec{
		method:       http.MethodGet,
		registerPath: "/transaction",
		requestPath:  "/transaction",
		handler:      ListTransactions,
	})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, w.Code)

	got := map[string]float64{}
	nights := map[string]bool{}
	for _, raw := range response["data"].(map[string]interface{})["transactions"].([]interface{}) {
		tx := raw.(map[string]interface{})
		key := fmt.Sprintf("%v|%v", tx["therapist_name"], tx["treatment_date"])
		got[key] = tx["night_session_bonus"].(float64)
		nights[key] = tx["is_night_session"].(bool)
	}
	assert.Equal(t, float64(50000), got["Night Therapist|2026-03-10 18:00"])
	assert.True(t, nights["Night Therapist|2026-03-10 18:00"])
	assert.Zero(t, got["Night Therapist|2026-03-10 10:00"])
	assert.Zero(t, got["Day Therapist|2026-03-10 19:00"])
	assert.False(t, nights["Day Therapist|2026-03-10 19:00"])
}
