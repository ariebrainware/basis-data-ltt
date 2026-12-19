package endpoint

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/util"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// leaveValidationError is a user-facing validation failure.
type leaveValidationError struct{ msg string }

func (e *leaveValidationError) Error() string { return e.msg }

func leaveUserError(format string, args ...interface{}) error {
	return &leaveValidationError{msg: fmt.Sprintf(format, args...)}
}

// respondLeaveError maps validation errors to 400 and everything else to 500.
func respondLeaveError(c *gin.Context, err error, serverMsg string) {
	var ve *leaveValidationError
	if errors.As(err, &ve) {
		util.CallUserError(c, util.APIErrorParams{Msg: ve.msg, Err: err})
		return
	}
	util.CallServerError(c, util.APIErrorParams{Msg: serverMsg, Err: err})
}

// prepareLeave normalizes a leave's fields, computes Days and enforces the business rules:
// valid type and dates, at least one work day, no overlap with the employee's other leaves,
// and, for annual leave, eligibility and the yearly quota.
func prepareLeave(db *gorm.DB, leave *model.Leave) error {
	leave.Type = strings.ToLower(strings.TrimSpace(leave.Type))
	if !model.IsValidLeaveType(leave.Type) {
		return leaveUserError("type must be one of: annual, sick, unpaid")
	}
	start, err := parseHRDate(leave.StartDate)
	if err != nil {
		return leaveUserError("Invalid start_date. Use YYYY-MM-DD")
	}
	end, err := parseHRDate(leave.EndDate)
	if err != nil {
		return leaveUserError("Invalid end_date. Use YYYY-MM-DD")
	}
	if end.Before(start) {
		return leaveUserError("end_date must not be before start_date")
	}
	if end.Sub(start).Hours()/24 >= 366 {
		return leaveUserError("Leave must be shorter than one year")
	}
	leave.StartDate = start.Format(model.DateLayout)
	leave.EndDate = end.Format(model.DateLayout)
	leave.Reason = strings.TrimSpace(leave.Reason)

	var emp model.Employee
	if err := db.First(&emp, leave.EmployeeID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return leaveUserError("Employee not found")
		}
		return err
	}

	schedule := model.DefaultWorkSchedule()
	leave.Days = schedule.CountWorkDays(start, end)
	if leave.Days == 0 {
		return leaveUserError("The selected dates contain no work days")
	}

	var overlap int64
	q := db.Model(&model.Leave{}).Where("employee_id = ? AND start_date <= ? AND end_date >= ?", leave.EmployeeID, leave.EndDate, leave.StartDate)
	if leave.ID != 0 {
		q = q.Where("id <> ?", leave.ID)
	}
	if err := q.Count(&overlap).Error; err != nil {
		return err
	}
	if overlap > 0 {
		return leaveUserError("This employee already has leave on some of these dates")
	}

	if leave.Type != model.LeaveTypeAnnual {
		return nil
	}
	if start.Year() != end.Year() {
		return leaveUserError("Annual leave cannot span two years; record it as two leaves")
	}
	if from, ok := model.AnnualLeaveEligibleFrom(emp.JoinedDate); ok && start.Before(from) {
		return leaveUserError("Annual leave is available after %d months of service (from %s)", model.AnnualLeaveEligibilityMonths, from.Format(model.DateLayout))
	}
	yearLeaves, err := loadYearLeaves(db, start.Year(), leave.EmployeeID)
	if err != nil {
		return err
	}
	used := 0
	for _, l := range yearLeaves {
		if l.Type == model.LeaveTypeAnnual && l.ID != leave.ID {
			used += l.Days
		}
	}
	if used+leave.Days > model.AnnualLeaveQuota {
		return leaveUserError("Not enough annual leave: %d of %d days left in %d, this leave needs %d", model.AnnualLeaveQuota-used, model.AnnualLeaveQuota, start.Year(), leave.Days)
	}
	return nil
}

// loadYearLeaves returns leaves starting in the given year, optionally for one employee.
func loadYearLeaves(db *gorm.DB, year int, employeeID uint) ([]model.Leave, error) {
	var leaves []model.Leave
	q := db.Where("start_date >= ? AND start_date <= ?", fmt.Sprintf("%04d-01-01", year), fmt.Sprintf("%04d-12-31", year))
	if employeeID > 0 {
		q = q.Where("employee_id = ?", employeeID)
	}
	err := q.Find(&leaves).Error
	return leaves, err
}

func parseOptionalEmployeeID(c *gin.Context) (uint, bool) {
	raw := strings.TrimSpace(c.Query("employee_id"))
	if raw == "" {
		return 0, true
	}
	v, err := strconv.ParseUint(raw, 10, strconv.IntSize)
	if err != nil || v == 0 {
		util.CallUserError(c, util.APIErrorParams{Msg: "Invalid employee_id", Err: fmt.Errorf("invalid employee_id %q", raw)})
		return 0, false
	}
	return uint(v), true
}

func loadLeaveOrAbort(c *gin.Context, db *gorm.DB) (model.Leave, bool) {
	id, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id == 0 {
		util.CallUserError(c, util.APIErrorParams{Msg: "Invalid leave ID", Err: fmt.Errorf("leave ID must be a positive integer")})
		return model.Leave{}, false
	}
	var leave model.Leave
	if err := db.First(&leave, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			util.CallErrorNotFound(c, util.APIErrorParams{Msg: "Leave not found", Err: err})
		} else {
			util.CallServerError(c, util.APIErrorParams{Msg: "Failed to retrieve leave", Err: err})
		}
		return model.Leave{}, false
	}
	return leave, true
}

// ListLeaves godoc
// @Summary      List leaves
// @Description  Leaves with employee names, filtered by employee, type and an overlapping date range
// @Tags         Leave
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        employee_id query int false "Employee ID"
// @Param        type query string false "annual, sick or unpaid"
// @Param        start_date query string false "Leaves ending on or after this date (YYYY-MM-DD)"
// @Param        end_date query string false "Leaves starting on or before this date (YYYY-MM-DD)"
// @Param        limit query int false "Limit" default(100)
// @Param        offset query int false "Offset" default(0)
// @Success      200 {object} util.APIResponse{data=[]model.LeaveWithEmployee} "Leaves retrieved"
// @Failure      400 {object} util.APIResponse "Invalid query parameters"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /leave [get]
func ListLeaves(c *gin.Context) {
	employeeID, ok := parseOptionalEmployeeID(c)
	if !ok {
		return
	}
	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}

	q := db.Table("leaves").
		Select("leaves.*, employees.full_name AS employee_name").
		Joins("LEFT JOIN employees ON employees.id = leaves.employee_id").
		Where("leaves.deleted_at IS NULL")
	if employeeID > 0 {
		q = q.Where("leaves.employee_id = ?", employeeID)
	}
	if t := strings.ToLower(strings.TrimSpace(c.Query("type"))); t != "" {
		if !model.IsValidLeaveType(t) {
			util.CallUserError(c, util.APIErrorParams{Msg: "type must be one of: annual, sick, unpaid", Err: fmt.Errorf("invalid type %q", t)})
			return
		}
		q = q.Where("leaves.type = ?", t)
	}
	if raw := strings.TrimSpace(c.Query("start_date")); raw != "" {
		d, err := parseHRDate(raw)
		if err != nil {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid start_date. Use YYYY-MM-DD", Err: err})
			return
		}
		q = q.Where("leaves.end_date >= ?", d.Format(model.DateLayout))
	}
	if raw := strings.TrimSpace(c.Query("end_date")); raw != "" {
		d, err := parseHRDate(raw)
		if err != nil {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid end_date. Use YYYY-MM-DD", Err: err})
			return
		}
		q = q.Where("leaves.start_date <= ?", d.Format(model.DateLayout))
	}

	limit := parsePositiveInt(c.Query("limit"), 100, 500)
	offset := parsePositiveInt(c.Query("offset"), 0, 0)
	leaves := []model.LeaveWithEmployee{}
	if err := q.Order("leaves.start_date DESC, leaves.id DESC").Limit(limit).Offset(offset).Scan(&leaves).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to retrieve leaves", Err: err})
		return
	}
	util.CallSuccessOK(c, util.APISuccessParams{Msg: "Leaves retrieved", Data: leaves})
}

// CreateLeave godoc
// @Summary      Record a leave
// @Description  Record annual, sick or unpaid leave. Days are counted on scheduled work days. Annual leave requires 12 months of service and is limited to 12 days per year.
// @Tags         Leave
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        request body model.CreateLeaveRequest true "Leave"
// @Success      200 {object} util.APIResponse{data=model.Leave} "Leave created"
// @Failure      400 {object} util.APIResponse "Invalid request or rule violated"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /leave [post]
func CreateLeave(c *gin.Context) {
	var req model.CreateLeaveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body", Err: err})
		return
	}
	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}
	leave := model.Leave{EmployeeID: req.EmployeeID, Type: req.Type, StartDate: req.StartDate, EndDate: req.EndDate, Reason: req.Reason}
	if err := prepareLeave(db, &leave); err != nil {
		respondLeaveError(c, err, "Failed to validate leave")
		return
	}
	if err := db.Create(&leave).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to create leave", Err: err})
		return
	}
	util.CallSuccessOK(c, util.APISuccessParams{Msg: "Leave created", Data: leave})
}

// UpdateLeave godoc
// @Summary      Update a leave
// @Description  Change a leave's type, dates or reason; the same rules as creation apply
// @Tags         Leave
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path int true "Leave ID"
// @Param        request body model.UpdateLeaveRequest true "Fields to change"
// @Success      200 {object} util.APIResponse{data=model.Leave} "Leave updated"
// @Failure      400 {object} util.APIResponse "Invalid request or rule violated"
// @Failure      404 {object} util.APIResponse "Leave not found"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /leave/{id} [patch]
func UpdateLeave(c *gin.Context) {
	var req model.UpdateLeaveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request body", Err: err})
		return
	}
	if req.Type == nil && req.StartDate == nil && req.EndDate == nil && req.Reason == nil {
		util.CallUserError(c, util.APIErrorParams{Msg: "No fields to update", Err: fmt.Errorf("empty update payload")})
		return
	}
	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}
	leave, ok := loadLeaveOrAbort(c, db)
	if !ok {
		return
	}
	if req.Type != nil {
		leave.Type = *req.Type
	}
	if req.StartDate != nil {
		leave.StartDate = *req.StartDate
	}
	if req.EndDate != nil {
		leave.EndDate = *req.EndDate
	}
	if req.Reason != nil {
		leave.Reason = *req.Reason
	}
	if err := prepareLeave(db, &leave); err != nil {
		respondLeaveError(c, err, "Failed to validate leave")
		return
	}
	if err := db.Save(&leave).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to update leave", Err: err})
		return
	}
	util.CallSuccessOK(c, util.APISuccessParams{Msg: "Leave updated", Data: leave})
}

// DeleteLeave godoc
// @Summary      Delete a leave
// @Description  Soft delete a leave, returning its days to the balance
// @Tags         Leave
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path int true "Leave ID"
// @Success      200 {object} util.APIResponse "Leave deleted"
// @Failure      404 {object} util.APIResponse "Leave not found"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /leave/{id} [delete]
func DeleteLeave(c *gin.Context) {
	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}
	leave, ok := loadLeaveOrAbort(c, db)
	if !ok {
		return
	}
	if err := db.Delete(&leave).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to delete leave", Err: err})
		return
	}
	util.CallSuccessOK(c, util.APISuccessParams{Msg: "Leave deleted", Data: nil})
}

// GetLeaveBalance godoc
// @Summary      Annual leave balance
// @Description  Annual leave quota, used and remaining days per employee for a year, plus sick and unpaid days taken
// @Tags         Leave
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        year query int false "Year (defaults to the current year)"
// @Param        employee_id query int false "Employee ID"
// @Success      200 {object} util.APIResponse{data=[]model.LeaveBalance} "Leave balance retrieved"
// @Failure      400 {object} util.APIResponse "Invalid query parameters"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /leave/balance [get]
func GetLeaveBalance(c *gin.Context) {
	year := time.Now().Year()
	if raw := strings.TrimSpace(c.Query("year")); raw != "" {
		y, err := strconv.Atoi(raw)
		if err != nil || y < 2000 || y > 2100 {
			util.CallUserError(c, util.APIErrorParams{Msg: "Invalid year", Err: fmt.Errorf("invalid year %q", raw)})
			return
		}
		year = y
	}
	employeeID, ok := parseOptionalEmployeeID(c)
	if !ok {
		return
	}
	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}

	var employees []model.Employee
	q := db.Order("full_name ASC")
	if employeeID > 0 {
		q = q.Where("id = ?", employeeID)
	}
	if err := q.Find(&employees).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to load employees", Err: err})
		return
	}
	leaves, err := loadYearLeaves(db, year, employeeID)
	if err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to load leaves", Err: err})
		return
	}
	byEmp := map[uint][]model.Leave{}
	for _, l := range leaves {
		byEmp[l.EmployeeID] = append(byEmp[l.EmployeeID], l)
	}
	balances := make([]model.LeaveBalance, 0, len(employees))
	for _, e := range employees {
		balances = append(balances, model.ComputeLeaveBalance(e, year, byEmp[e.ID]))
	}
	util.CallSuccessOK(c, util.APISuccessParams{Msg: "Leave balance retrieved", Data: balances})
}
