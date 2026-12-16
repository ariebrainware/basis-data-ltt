package endpoint

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ariebrainware/basis-data-ltt/middleware"
	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// setupPatientCodeTest returns a test DB with the patient and patient_codes
// tables, a J counter at 10, and a router serving create and update.
func setupPatientCodeTest(t *testing.T) (*gorm.DB, *gin.Engine) {
	t.Helper()
	db := setupTestDB(t)
	if err := db.AutoMigrate(&model.PatientCode{}, &model.User{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	db.Unscoped().Where("1 = 1").Delete(&model.PatientCode{})
	if err := db.Create(&model.PatientCode{Alphabet: "J", Number: 10, Code: "J10"}).Error; err != nil {
		t.Fatalf("seed counter: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.DatabaseMiddleware(db))
	r.POST("/patient", CreatePatient)
	r.PATCH("/patient/:id", UpdatePatient)
	return db, r
}

func postPatient(t *testing.T, r *gin.Engine, body map[string]interface{}) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/patient", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	return rr
}

func seedPatient(t *testing.T, db *gorm.DB, name, code, phone string) model.Patient {
	t.Helper()
	p := model.Patient{FullName: name, PatientCode: code, PhoneNumber: phone}
	if err := db.Create(&p).Error; err != nil {
		t.Fatalf("seed patient: %v", err)
	}
	return p
}

func countPatientsWithCode(t *testing.T, db *gorm.DB, code string) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&model.Patient{}).Where("patient_code = ?", code).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

func counterNumber(t *testing.T, db *gorm.DB, alphabet string) int {
	t.Helper()
	var pc model.PatientCode
	if err := db.Where("alphabet = ?", alphabet).First(&pc).Error; err != nil {
		t.Fatalf("load counter: %v", err)
	}
	return pc.Number
}

func TestCreatePatientGeneratesNextCode(t *testing.T) {
	db, r := setupPatientCodeTest(t)

	rr := postPatient(t, r, map[string]interface{}{"full_name": "Joko", "phone_number": []string{"0811"}})
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.String())
	}
	if n := countPatientsWithCode(t, db, "J11"); n != 1 {
		t.Fatalf("patients with J11 = %d, want 1", n)
	}
	if got := counterNumber(t, db, "J"); got != 11 {
		t.Fatalf("counter = %d, want 11", got)
	}
}

func TestCreatePatientSkipsCodesAlreadyTaken(t *testing.T) {
	db, r := setupPatientCodeTest(t)
	// J11 and J12 were typed in by hand, so the counter lags behind them.
	seedPatient(t, db, "JANE", "J11", "0800")
	seedPatient(t, db, "JOHN", "J12", "0801")

	rr := postPatient(t, r, map[string]interface{}{"full_name": "Joko", "phone_number": []string{"0811"}})
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.String())
	}
	for _, code := range []string{"J11", "J12", "J13"} {
		if n := countPatientsWithCode(t, db, code); n != 1 {
			t.Fatalf("patients with %s = %d, want 1", code, n)
		}
	}
	if got := counterNumber(t, db, "J"); got != 13 {
		t.Fatalf("counter = %d, want 13", got)
	}
}

func TestCreatePatientRejectsTakenRequestedCode(t *testing.T) {
	db, r := setupPatientCodeTest(t)
	seedPatient(t, db, "YASIN KOSASIH", "Y71", "0812")

	// A re-entry of an existing patient under the same typed-in code, with the
	// name spelled differently: what made the 2025 duplicates.
	rr := postPatient(t, r, map[string]interface{}{
		"full_name":    "Yasin Kosaih",
		"phone_number": []string{"0899"},
		"patient_code": " Y71 ",
	})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rr.Code, rr.Body.String())
	}
	if n := countPatientsWithCode(t, db, "Y71"); n != 1 {
		t.Fatalf("patients with Y71 = %d, want 1", n)
	}
}

func TestCreatePatientAllowsCodeOfDeletedPatient(t *testing.T) {
	db, r := setupPatientCodeTest(t)
	old := seedPatient(t, db, "OLD", "J50", "0800")
	if err := db.Delete(&old).Error; err != nil {
		t.Fatalf("soft delete: %v", err)
	}

	rr := postPatient(t, r, map[string]interface{}{
		"full_name": "Joko", "phone_number": []string{"0811"}, "patient_code": "J50",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.String())
	}
}

func TestCreatePatientInTxRejectsDuplicateNameAndPhone(t *testing.T) {
	db, _ := setupPatientCodeTest(t)
	seedPatient(t, db, "JOKO", "J5", "0811")

	// The handler's pre-check outside the transaction is what a racing second
	// request slips past; the re-check inside the transaction must still hold.
	req := createPatientRequest{FullName: "JOKO", PhoneNumber: []string{"0811"}}
	err := db.Transaction(func(tx *gorm.DB) error {
		return createPatientInTx(tx, req, []string{"0811"}, "")
	})
	if !errors.Is(err, errPatientDuplicate) {
		t.Fatalf("err = %v, want errPatientDuplicate", err)
	}
	if got := counterNumber(t, db, "J"); got != 10 {
		t.Fatalf("counter = %d, want 10 (unchanged)", got)
	}
}

func TestUpdatePatientRejectsCodeOfAnotherPatient(t *testing.T) {
	db, r := setupPatientCodeTest(t)
	seedPatient(t, db, "JANE", "J1", "0800")
	other := seedPatient(t, db, "JOHN", "J2", "0801")

	rr := doPatchPatient(t, r, other.ID, map[string]interface{}{"patient_code": "J1"})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rr.Code, rr.Body.String())
	}
	var reloaded model.Patient
	if err := db.First(&reloaded, other.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.PatientCode != "J2" {
		t.Fatalf("code = %q, want J2 (unchanged)", reloaded.PatientCode)
	}
}

func TestUpdatePatientKeepsOwnCodeAndTakesFreeCode(t *testing.T) {
	db, r := setupPatientCodeTest(t)
	p := seedPatient(t, db, "JOHN", "J2", "0801")

	// Sending the patient's own code back with other changes is fine.
	rr := doPatchPatient(t, r, p.ID, map[string]interface{}{"patient_code": "J2", "job": "Teacher"})
	if rr.Code != http.StatusOK {
		t.Fatalf("own code: status = %d, want 200: %s", rr.Code, rr.Body.String())
	}

	rr = doPatchPatient(t, r, p.ID, map[string]interface{}{"patient_code": "J99"})
	if rr.Code != http.StatusOK {
		t.Fatalf("free code: status = %d, want 200: %s", rr.Code, rr.Body.String())
	}
	if n := countPatientsWithCode(t, db, "J99"); n != 1 {
		t.Fatalf("patients with J99 = %d, want 1", n)
	}
}

func TestPatientCodePrefix(t *testing.T) {
	cases := map[string]string{"J12": "J", "y71": "Y", "": "", "123": "", "-A": ""}
	for in, want := range cases {
		if got := patientCodePrefix(in); got != want {
			t.Errorf("patientCodePrefix(%q) = %q, want %q", in, got, want)
		}
	}
}
