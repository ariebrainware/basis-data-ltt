package endpoint

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupHRTestRouter(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	r, db := setupEndpointTest(t)
	r.PATCH("/employee/:id", UpdateEmployee)
	r.GET("/attendance", ListAttendance)
	r.GET("/attendance/summary", GetAttendanceSummary)
	r.POST("/attendance/import", ImportAttendance)
	r.GET("/leave", ListLeaves)
	r.GET("/leave/balance", GetLeaveBalance)
	r.POST("/leave", CreateLeave)
	r.PATCH("/leave/:id", UpdateLeave)
	r.DELETE("/leave/:id", DeleteLeave)
	return r, db
}

func seedHREmployee(t *testing.T, db *gorm.DB, nik, name, joined string, fingerprint *int) model.Employee {
	t.Helper()
	e := model.Employee{NIK: nik, FullName: name, Gender: "Male", Address: "Batam", Religion: "Islam",
		PhoneNumber: "0812", Email: nik + "@example.com", JoinedDate: joined, Position: "Staff", FingerprintID: fingerprint}
	require.NoError(t, db.Create(&e).Error)
	return e
}

func intPtr(v int) *int { return &v }

func TestImportAttendance_ReplacesPeriodAndReportsUnmatched(t *testing.T) {
	r, db := setupHRTestRouter(t)
	eric := seedHREmployee(t, db, "1", "Eric", "2024-01-01", intPtr(3))
	// Stale row inside the period should be replaced; row outside must survive.
	require.NoError(t, db.Create(&[]model.Attendance{
		model.NewAttendance(eric.ID, "2026-11-10", []string{"09:00"}, model.AttendanceSourceFingerprint),
		model.NewAttendance(eric.ID, "2026-10-31", []string{"08:00", "17:00"}, model.AttendanceSourceFingerprint),
	}).Error)

	w, resp, err := performRequest(r, requestSpec{method: http.MethodPost, requestPath: "/attendance/import", body: map[string]interface{}{
		"start_date": "2026-11-01", "end_date": "2026-11-30",
		"records": []map[string]interface{}{
			{"fingerprint_id": 3, "date": "2026-11-02", "punches": []string{"17:20", "08:00"}},
			{"fingerprint_id": 3, "date": "2026-11-02", "punches": []string{"12:00"}},
			{"fingerprint_id": 3, "date": "2026-11-03", "punches": []string{"08:30"}},
			{"fingerprint_id": 99, "date": "2026-11-02", "punches": []string{"08:00"}},
		},
	}})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	data := resp["data"].(map[string]interface{})
	assert.Equal(t, float64(2), data["imported"])
	assert.Equal(t, float64(1), data["employees"])
	assert.Equal(t, []interface{}{float64(99)}, data["unmatched_fingerprint_ids"])

	var rows []model.Attendance
	require.NoError(t, db.Order("date").Find(&rows).Error)
	require.Len(t, rows, 3)
	assert.Equal(t, "2026-10-31", rows[0].Date)
	assert.Equal(t, "08:00,12:00,17:20", rows[1].Punches)
	assert.Equal(t, "08:00", rows[1].CheckIn)
	assert.Equal(t, "17:20", rows[1].CheckOut)
	assert.Equal(t, "", rows[2].CheckOut)

	// Re-importing the same period is idempotent.
	w, _, err = performRequest(r, requestSpec{method: http.MethodPost, requestPath: "/attendance/import", body: map[string]interface{}{
		"start_date": "2026-11-01", "end_date": "2026-11-30",
		"records": []map[string]interface{}{{"fingerprint_id": 3, "date": "2026-11-02", "punches": []string{"08:00", "17:20"}}},
	}})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var count int64
	db.Model(&model.Attendance{}).Count(&count)
	assert.Equal(t, int64(2), count)
}

func TestImportAttendance_RejectsBadInput(t *testing.T) {
	r, _ := setupHRTestRouter(t)
	cases := []map[string]interface{}{
		{"start_date": "2026-11-01", "end_date": "2026-11-30", "records": []map[string]interface{}{{"fingerprint_id": 1, "date": "2026-12-01", "punches": []string{"08:00"}}}},
		{"start_date": "2026-11-01", "end_date": "2026-11-30", "records": []map[string]interface{}{{"fingerprint_id": 1, "date": "2026-11-02", "punches": []string{"8am"}}}},
		{"start_date": "2026-11-30", "end_date": "2026-11-01", "records": []map[string]interface{}{}},
		{"start_date": "2026-01-01", "end_date": "2026-12-31", "records": []map[string]interface{}{}},
	}
	for i, body := range cases {
		w, _, err := performRequest(r, requestSpec{method: http.MethodPost, requestPath: "/attendance/import", body: body})
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadRequest, w.Code, "case %d: %s", i, w.Body.String())
	}
}

func TestAttendanceSummaryAndList(t *testing.T) {
	r, db := setupHRTestRouter(t)
	eric := seedHREmployee(t, db, "1", "Eric", "2024-01-01", intPtr(3))
	seedHREmployee(t, db, "2", "Wulan", "2024-01-01", nil)
	require.NoError(t, db.Create(&[]model.Attendance{
		model.NewAttendance(eric.ID, "2026-11-02", []string{"08:30", "17:00"}, model.AttendanceSourceFingerprint),
		model.NewAttendance(eric.ID, "2026-11-03", []string{"08:00"}, model.AttendanceSourceFingerprint),
	}).Error)

	w, resp, err := performRequest(r, requestSpec{method: http.MethodGet, requestPath: "/attendance/summary?start_date=2026-11-02&end_date=2026-11-04"})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	data := resp["data"].(map[string]interface{})
	assert.Equal(t, "08:00", data["schedule"].(map[string]interface{})["start"])
	emps := data["employees"].([]interface{})
	require.Len(t, emps, 2)
	e := emps[0].(map[string]interface{})
	assert.Equal(t, "Eric", e["full_name"])
	assert.Equal(t, float64(2), e["present_days"])
	assert.Equal(t, float64(1), e["late_count"])
	assert.Equal(t, float64(1), e["incomplete_count"])
	assert.Equal(t, float64(1), e["absent_days"])

	w, resp, err = performRequest(r, requestSpec{method: http.MethodGet, requestPath: "/attendance?start_date=2026-11-01&end_date=2026-11-30&employee_id=" + uintStr(eric.ID)})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Len(t, resp["data"].([]interface{}), 2)

	w, _, err = performRequest(r, requestSpec{method: http.MethodGet, requestPath: "/attendance/summary?start_date=bad&end_date=2026-11-04"})
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestUpdateEmployee_FingerprintID(t *testing.T) {
	r, db := setupHRTestRouter(t)
	a := seedHREmployee(t, db, "1", "Eric", "2024-01-01", intPtr(3))
	b := seedHREmployee(t, db, "2", "Wulan", "2024-01-01", nil)

	w, _, err := performRequest(r, requestSpec{method: http.MethodPatch, requestPath: "/employee/" + uintStr(b.ID), body: map[string]interface{}{"fingerprint_id": 3}})
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, w.Code, "duplicate fingerprint must be rejected")

	w, _, err = performRequest(r, requestSpec{method: http.MethodPatch, requestPath: "/employee/" + uintStr(b.ID), body: map[string]interface{}{"fingerprint_id": 11}})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	// Unlink with 0, then a soft-deleted holder releases its ID for reuse.
	w, _, err = performRequest(r, requestSpec{method: http.MethodPatch, requestPath: "/employee/" + uintStr(b.ID), body: map[string]interface{}{"fingerprint_id": 0}})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var reloaded model.Employee
	require.NoError(t, db.First(&reloaded, b.ID).Error)
	assert.Nil(t, reloaded.FingerprintID)

	require.NoError(t, db.Delete(&a).Error)
	w, _, err = performRequest(r, requestSpec{method: http.MethodPatch, requestPath: "/employee/" + uintStr(b.ID), body: map[string]interface{}{"fingerprint_id": 3}})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
}

func TestLeaveRules(t *testing.T) {
	r, db := setupHRTestRouter(t)
	senior := seedHREmployee(t, db, "1", "Eric", "2024-01-01", nil)
	junior := seedHREmployee(t, db, "2", "Fara", "2026-06-01", nil)

	post := func(body map[string]interface{}) (int, map[string]interface{}) {
		w, resp, err := performRequest(r, requestSpec{method: http.MethodPost, requestPath: "/leave", body: body})
		require.NoError(t, err)
		return w.Code, resp
	}

	// Mon 2026-11-02 .. Sun 2026-11-08 covers 6 work days.
	code, resp := post(map[string]interface{}{"employee_id": senior.ID, "type": "annual", "start_date": "2026-11-02", "end_date": "2026-11-08", "reason": "Trip"})
	require.Equal(t, http.StatusOK, code, resp)
	created := resp["data"].(map[string]interface{})
	assert.Equal(t, float64(6), created["days"])
	leaveID := uintStr(uint(created["ID"].(float64)))

	// Overlap rejected.
	code, _ = post(map[string]interface{}{"employee_id": senior.ID, "type": "sick", "start_date": "2026-11-08", "end_date": "2026-11-09"})
	assert.Equal(t, http.StatusBadRequest, code)

	// Exceeding the 12-day quota: 6 used, 7 more requested (Mon 9 .. Mon 16 = 7 work days).
	code, resp = post(map[string]interface{}{"employee_id": senior.ID, "type": "annual", "start_date": "2026-11-09", "end_date": "2026-11-16"})
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Contains(t, resp["msg"], "Not enough annual leave")

	// Junior is not yet eligible for annual leave, but sick leave is fine.
	code, resp = post(map[string]interface{}{"employee_id": junior.ID, "type": "annual", "start_date": "2026-11-02", "end_date": "2026-11-02"})
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Contains(t, resp["msg"], "12 months")
	code, _ = post(map[string]interface{}{"employee_id": junior.ID, "type": "sick", "start_date": "2026-11-02", "end_date": "2026-11-03"})
	assert.Equal(t, http.StatusOK, code)

	// Sunday-only leave has no work days; unknown type rejected.
	code, _ = post(map[string]interface{}{"employee_id": junior.ID, "type": "unpaid", "start_date": "2026-11-08", "end_date": "2026-11-08"})
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = post(map[string]interface{}{"employee_id": junior.ID, "type": "holiday", "start_date": "2026-11-10", "end_date": "2026-11-10"})
	assert.Equal(t, http.StatusBadRequest, code)

	// Balance reflects usage.
	w, resp, err := performRequest(r, requestSpec{method: http.MethodGet, requestPath: "/leave/balance?year=2026"})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	balances := resp["data"].([]interface{})
	require.Len(t, balances, 2)
	eric := balances[0].(map[string]interface{})
	assert.Equal(t, "Eric", eric["full_name"])
	assert.Equal(t, float64(6), eric["remaining"])
	fara := balances[1].(map[string]interface{})
	assert.Equal(t, false, fara["eligible"])
	assert.Equal(t, float64(2), fara["sick_days"])

	// Shrinking the leave frees quota, so the earlier request now fits partially.
	w, resp, err = performRequest(r, requestSpec{method: http.MethodPatch, requestPath: "/leave/" + leaveID, body: map[string]interface{}{"end_date": "2026-11-03"}})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, float64(2), resp["data"].(map[string]interface{})["days"])

	// List with employee names, filtered by type.
	w, resp, err = performRequest(r, requestSpec{method: http.MethodGet, requestPath: "/leave?type=sick"})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	list := resp["data"].([]interface{})
	require.Len(t, list, 1)
	assert.Equal(t, "Fara", list[0].(map[string]interface{})["employee_name"])

	// Delete, then it disappears from the list.
	w, _, err = performRequest(r, requestSpec{method: http.MethodDelete, requestPath: "/leave/" + leaveID})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, w.Code)
	w, resp, err = performRequest(r, requestSpec{method: http.MethodGet, requestPath: "/leave?employee_id=" + uintStr(senior.ID)})
	require.NoError(t, err)
	assert.Len(t, resp["data"].([]interface{}), 0)

	w, _, err = performRequest(r, requestSpec{method: http.MethodDelete, requestPath: "/leave/" + leaveID})
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func uintStr(v uint) string { return strconv.FormatUint(uint64(v), 10) }
