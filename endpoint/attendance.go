package endpoint

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/util"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// maxHRRangeDays caps attendance queries and imports to roughly two months.
const maxHRRangeDays = 62

// parseHRDate parses a YYYY-MM-DD (or RFC3339) date into a UTC midnight time.
func parseHRDate(raw string) (time.Time, error) {
	normalized, err := normalizeExpenseDate(raw)
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(model.DateLayout, normalized)
}

// parseHRDateRange validates a start/end pair and writes a 400 response on failure.
func parseHRDateRange(c *gin.Context, startRaw, endRaw string, maxDays int) (time.Time, time.Time, bool) {
	start, err := parseHRDate(startRaw)
	if err != nil {
		util.CallUserError(c, util.APIErrorParams{Msg: "Invalid start_date. Use YYYY-MM-DD", Err: err})
		return time.Time{}, time.Time{}, false
	}
	end, err := parseHRDate(endRaw)
	if err != nil {
		util.CallUserError(c, util.APIErrorParams{Msg: "Invalid end_date. Use YYYY-MM-DD", Err: err})
		return time.Time{}, time.Time{}, false
	}
	if end.Before(start) {
		util.CallUserError(c, util.APIErrorParams{Msg: "end_date must not be before start_date", Err: fmt.Errorf("invalid date range")})
		return time.Time{}, time.Time{}, false
	}
	if maxDays > 0 && end.Sub(start).Hours()/24 >= float64(maxDays) {
		util.CallUserError(c, util.APIErrorParams{Msg: fmt.Sprintf("Date range must be at most %d days", maxDays), Err: fmt.Errorf("date range too long")})
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
}

// todayUTC returns today's local calendar date as a UTC midnight time, comparable with parsed HR dates.
func todayUTC() time.Time {
	t, _ := time.Parse(model.DateLayout, time.Now().Format(model.DateLayout))
	return t
}

type importKey struct {
	fingerprintID int
	date          string
}

// ImportAttendance godoc
// @Summary      Import fingerprint attendance
// @Description  Replace attendance for matched employees within [start_date, end_date] with the punches parsed from the fingerprint machine export. Fingerprint IDs not linked to an employee are skipped and reported.
// @Tags         Attendance
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        request body model.ImportAttendanceRequest true "Parsed attendance records"
// @Success      200 {object} util.APIResponse{data=model.ImportAttendanceResult} "Attendance imported"
// @Failure      400 {object} util.APIResponse "Invalid payload"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /attendance/import [post]
func ImportAttendance(c *gin.Context) {
	var req model.ImportAttendanceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body", Err: err})
		return
	}
	start, end, ok := parseHRDateRange(c, req.StartDate, req.EndDate, maxHRRangeDays)
	if !ok {
		return
	}

	// Merge and validate records, keyed by fingerprint user and day.
	merged := map[importKey][]string{}
	fingerprintSet := map[int]bool{}
	for i, rec := range req.Records {
		d, err := parseHRDate(rec.Date)
		if err != nil || d.Before(start) || d.After(end) {
			util.CallUserError(c, util.APIErrorParams{Msg: fmt.Sprintf("Record %d has a date outside the import period", i+1), Err: fmt.Errorf("invalid record date %q", rec.Date)})
			return
		}
		if _, err := model.NormalizePunches(rec.Punches); err != nil {
			util.CallUserError(c, util.APIErrorParams{Msg: fmt.Sprintf("Record %d has an invalid punch time", i+1), Err: err})
			return
		}
		key := importKey{fingerprintID: rec.FingerprintID, date: d.Format(model.DateLayout)}
		merged[key] = append(merged[key], rec.Punches...)
		fingerprintSet[rec.FingerprintID] = true
	}

	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}

	fingerprintIDs := make([]int, 0, len(fingerprintSet))
	for id := range fingerprintSet {
		fingerprintIDs = append(fingerprintIDs, id)
	}
	sort.Ints(fingerprintIDs)

	var employees []model.Employee
	if len(fingerprintIDs) > 0 {
		if err := db.Where("fingerprint_id IN ?", fingerprintIDs).Find(&employees).Error; err != nil {
			util.CallServerError(c, util.APIErrorParams{Msg: "Failed to load employees", Err: err})
			return
		}
	}
	employeeByFingerprint := map[int]uint{}
	employeeIDs := make([]uint, 0, len(employees))
	for _, e := range employees {
		employeeByFingerprint[*e.FingerprintID] = e.ID
		employeeIDs = append(employeeIDs, e.ID)
	}

	result := model.ImportAttendanceResult{Employees: len(employees), UnmatchedFingerprints: []int{}}
	for _, id := range fingerprintIDs {
		if _, found := employeeByFingerprint[id]; !found {
			result.UnmatchedFingerprints = append(result.UnmatchedFingerprints, id)
		}
	}

	rows := make([]model.Attendance, 0, len(merged))
	for key, punches := range merged {
		empID, found := employeeByFingerprint[key.fingerprintID]
		if !found {
			continue
		}
		normalized, _ := model.NormalizePunches(punches)
		rows = append(rows, model.NewAttendance(empID, key.date, normalized, model.AttendanceSourceFingerprint))
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].EmployeeID != rows[j].EmployeeID {
			return rows[i].EmployeeID < rows[j].EmployeeID
		}
		return rows[i].Date < rows[j].Date
	})

	err := db.Transaction(func(tx *gorm.DB) error {
		if len(employeeIDs) > 0 {
			if err := tx.Where("employee_id IN ? AND date >= ? AND date <= ?", employeeIDs, start.Format(model.DateLayout), end.Format(model.DateLayout)).
				Delete(&model.Attendance{}).Error; err != nil {
				return err
			}
		}
		if len(rows) > 0 {
			return tx.CreateInBatches(&rows, 200).Error
		}
		return nil
	})
	if err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to import attendance", Err: err})
		return
	}

	result.Imported = len(rows)
	util.CallSuccessOK(c, util.APISuccessParams{Msg: "Attendance imported", Data: result})
}

// ListAttendance godoc
// @Summary      List attendance records
// @Description  Daily attendance records within a date range, optionally for one employee
// @Tags         Attendance
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        start_date query string true "Start date (YYYY-MM-DD)"
// @Param        end_date query string true "End date (YYYY-MM-DD)"
// @Param        employee_id query int false "Employee ID"
// @Success      200 {object} util.APIResponse{data=[]model.Attendance} "Attendance retrieved"
// @Failure      400 {object} util.APIResponse "Invalid query parameters"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /attendance [get]
func ListAttendance(c *gin.Context) {
	start, end, ok := parseHRDateRange(c, c.Query("start_date"), c.Query("end_date"), maxHRRangeDays)
	if !ok {
		return
	}
	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}

	q := db.Where("date >= ? AND date <= ?", start.Format(model.DateLayout), end.Format(model.DateLayout))
	if raw := strings.TrimSpace(c.Query("employee_id")); raw != "" {
		empID, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || empID == 0 {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid employee_id", Err: fmt.Errorf("invalid employee_id %q", raw)})
			return
		}
		q = q.Where("employee_id = ?", empID)
	}

	records := []model.Attendance{}
	if err := q.Order("date ASC, employee_id ASC").Find(&records).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to retrieve attendance", Err: err})
		return
	}
	util.CallSuccessOK(c, util.APISuccessParams{Msg: "Attendance retrieved", Data: records})
}

// loadLeavesOverlapping returns non-deleted leaves that overlap [start, end].
func loadLeavesOverlapping(db *gorm.DB, start, end string, employeeID uint) ([]model.Leave, error) {
	var leaves []model.Leave
	q := db.Where("start_date <= ? AND end_date >= ?", end, start)
	if employeeID > 0 {
		q = q.Where("employee_id = ?", employeeID)
	}
	err := q.Find(&leaves).Error
	return leaves, err
}

// GetAttendanceSummary godoc
// @Summary      Attendance recap
// @Description  Per-employee recap (present, late, early leave, incomplete punches, hours, leave and absent days) for a period, judged against the global work schedule
// @Tags         Attendance
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        start_date query string true "Start date (YYYY-MM-DD)"
// @Param        end_date query string true "End date (YYYY-MM-DD)"
// @Success      200 {object} util.APIResponse{data=model.AttendanceSummaryResponse} "Attendance summary retrieved"
// @Failure      400 {object} util.APIResponse "Invalid query parameters"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /attendance/summary [get]
func GetAttendanceSummary(c *gin.Context) {
	start, end, ok := parseHRDateRange(c, c.Query("start_date"), c.Query("end_date"), maxHRRangeDays)
	if !ok {
		return
	}
	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}
	startStr, endStr := start.Format(model.DateLayout), end.Format(model.DateLayout)

	var employees []model.Employee
	if err := db.Order("full_name ASC").Find(&employees).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to load employees", Err: err})
		return
	}
	var records []model.Attendance
	if err := db.Where("date >= ? AND date <= ?", startStr, endStr).Find(&records).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to load attendance", Err: err})
		return
	}
	leaves, err := loadLeavesOverlapping(db, startStr, endStr, 0)
	if err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to load leaves", Err: err})
		return
	}

	recordsByEmp := map[uint][]model.Attendance{}
	for _, r := range records {
		recordsByEmp[r.EmployeeID] = append(recordsByEmp[r.EmployeeID], r)
	}
	leavesByEmp := map[uint][]model.Leave{}
	for _, l := range leaves {
		leavesByEmp[l.EmployeeID] = append(leavesByEmp[l.EmployeeID], l)
	}

	schedule := model.DefaultWorkSchedule()
	asOf := todayUTC()
	resp := model.AttendanceSummaryResponse{StartDate: startStr, EndDate: endStr, Schedule: schedule, Employees: make([]model.AttendanceSummary, 0, len(employees))}
	for _, e := range employees {
		resp.Employees = append(resp.Employees, model.SummarizeAttendance(e, recordsByEmp[e.ID], leavesByEmp[e.ID], start, end, asOf, schedule))
	}
	util.CallSuccessOK(c, util.APISuccessParams{Msg: "Attendance summary retrieved", Data: resp})
}
