package endpoint

import (
	"fmt"
	"net/http"
	"sort"
	"testing"

	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// scopeFixture: therapist A treated patient P-A; therapist B treated P-A and P-B.
// Therapists read everything but edit only their own records.
type scopeFixture struct {
	db       *gorm.DB
	r        *gin.Engine
	userA    model.User
	patientA model.Patient
	patientB model.Patient
	treatB   model.Treatment // B's session with P-B
}

func setupScopeFixture(t *testing.T) scopeFixture {
	r, db := setupTreatmentTest(t)
	userA, therapistA, _ := createUserWithSession(db, t, CreateUserSessionOpts{
		RoleID: model.RoleTherapist, Email: "scope-a@test.com", Token: "scope-a", CreateTherapist: true,
	})
	_, therapistB, _ := createUserWithSession(db, t, CreateUserSessionOpts{
		RoleID: model.RoleTherapist, Email: "scope-b@test.com", Token: "scope-b", CreateTherapist: true,
	})
	createTestTreatment(db, t, "SCA001", therapistA.ID)
	createTestTreatment(db, t, "SCA001", therapistB.ID)
	treatB := createTestTreatment(db, t, "SCB001", therapistB.ID)
	var pa, pb model.Patient
	require.NoError(t, db.Where("patient_code = ?", "SCA001").First(&pa).Error)
	require.NoError(t, db.Where("patient_code = ?", "SCB001").First(&pb).Error)
	return scopeFixture{db: db, r: r, userA: userA, patientA: pa, patientB: pb, treatB: treatB}
}

func asTherapist(user model.User, h gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("role_id", model.RoleTherapist)
		c.Set("user_id", user.ID)
		h(c)
	}
}

func listCodes(t *testing.T, resp map[string]interface{}, key string) []string {
	data, _ := resp["data"].(map[string]interface{})
	items, _ := data[key].([]interface{})
	var codes []string
	for _, it := range items {
		m := it.(map[string]interface{})
		codes = append(codes, fmt.Sprint(m["patient_code"]))
	}
	sort.Strings(codes)
	return codes
}

func TestTherapistSeesAllPatients(t *testing.T) {
	f := setupScopeFixture(t)
	w, resp, err := doRequestWithHandler(f.r, requestSpec{
		method: http.MethodGet, registerPath: "/patient", requestPath: "/patient",
		handler: asTherapist(f.userA, ListPatients),
	})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, []string{"SCA001", "SCB001"}, listCodes(t, resp, "patients"))
	data := resp["data"].(map[string]interface{})
	assert.EqualValues(t, 2, data["total"])
}

// Issue #338: a therapist sees treatments handled by other therapists too,
// including patients they have never treated.
func TestTherapistSeesAllTreatments(t *testing.T) {
	f := setupScopeFixture(t)
	w, resp, err := doRequestWithHandler(f.r, requestSpec{
		method: http.MethodGet, registerPath: "/treatment", requestPath: "/treatment",
		handler: asTherapist(f.userA, ListTreatments),
	})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, []string{"SCA001", "SCA001", "SCB001"}, listCodes(t, resp, "treatments"))
}

func TestTherapistCanReadButNotEditOtherPatient(t *testing.T) {
	f := setupScopeFixture(t)
	w, _, err := doRequestWithHandler(f.r, requestSpec{
		method: http.MethodGet, registerPath: "/patient/:id",
		requestPath: fmt.Sprintf("/patient/%d", f.patientB.ID),
		handler:     asTherapist(f.userA, GetPatientInfo),
	})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, w.Code)

	w, _, err = doRequestWithHandler(f.r, requestSpec{
		method: http.MethodPatch, registerPath: "/patient/:id",
		requestPath: fmt.Sprintf("/patient/%d", f.patientB.ID),
		handler:     asTherapist(f.userA, UpdatePatient),
		body:        map[string]interface{}{"job": "changed"},
	})
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	var pb model.Patient
	f.db.First(&pb, f.patientB.ID)
	assert.NotEqual(t, "changed", pb.Job)

	// Own patient can still be edited (route already registered above).
	w, _, err = performRequest(f.r, requestSpec{
		method: http.MethodPatch, registerPath: "/patient/:id",
		requestPath: fmt.Sprintf("/patient/%d", f.patientA.ID),
		handler:     asTherapist(f.userA, UpdatePatient),
		body:        map[string]interface{}{"job": "changed"},
	})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestTherapistCannotEditOtherTherapistsTreatment(t *testing.T) {
	f := setupScopeFixture(t)
	w, _, err := doRequestWithHandler(f.r, requestSpec{
		method: http.MethodPatch, registerPath: "/treatment/:id",
		requestPath: fmt.Sprintf("/treatment/%d", f.treatB.ID),
		handler:     asTherapist(f.userA, UpdateTreatment),
		body:        map[string]interface{}{"remarks": "hijack"},
	})
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}
