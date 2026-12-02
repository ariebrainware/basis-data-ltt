package model

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DateLayout is the canonical YYYY-MM-DD layout used by HR records.
const DateLayout = "2006-01-02"

// Attendance source values.
const (
	AttendanceSourceFingerprint = "fingerprint"
	AttendanceSourceManual      = "manual"
)

// Attendance is one employee's punches on one day.
// Rows are hard-deleted on re-import, so there is no soft-delete column and the
// (employee_id, date) unique index stays valid.
// @Description Daily attendance record
type Attendance struct {
	ID         uint      `json:"ID" gorm:"primarykey"`
	CreatedAt  time.Time `json:"CreatedAt"`
	UpdatedAt  time.Time `json:"UpdatedAt"`
	EmployeeID uint      `json:"employee_id" gorm:"column:employee_id;not null;uniqueIndex:idx_attendance_employee_date" example:"1"`
	Date       string    `json:"date" gorm:"column:date;size:10;not null;uniqueIndex:idx_attendance_employee_date;index" example:"2026-11-02"`
	// Punches holds every scan of the day as comma-separated HH:MM values, sorted ascending.
	Punches  string `json:"punches" gorm:"column:punches;size:255;not null" example:"08:00,17:20"`
	CheckIn  string `json:"check_in" gorm:"column:check_in;size:5" example:"08:00"`
	CheckOut string `json:"check_out" gorm:"column:check_out;size:5" example:"17:20"`
	Source   string `json:"source" gorm:"column:source;size:20;not null" example:"fingerprint"`
}

// AttendanceImportRecord is one day of punches for one fingerprint user.
// @Description Attendance import row parsed from the fingerprint machine export
type AttendanceImportRecord struct {
	FingerprintID int      `json:"fingerprint_id" binding:"required,min=1" example:"3"`
	Date          string   `json:"date" binding:"required" example:"2026-11-02"`
	Punches       []string `json:"punches" binding:"required,min=1"`
}

// ImportAttendanceRequest replaces fingerprint attendance in a period with the given records.
// @Description Attendance import payload
type ImportAttendanceRequest struct {
	StartDate string                   `json:"start_date" binding:"required" example:"2026-11-01"`
	EndDate   string                   `json:"end_date" binding:"required" example:"2026-11-30"`
	Records   []AttendanceImportRecord `json:"records" binding:"required,dive"`
}

// ImportAttendanceResult reports what an import did.
// @Description Attendance import result
type ImportAttendanceResult struct {
	Imported              int   `json:"imported" example:"240"`
	Employees             int   `json:"employees" example:"9"`
	UnmatchedFingerprints []int `json:"unmatched_fingerprint_ids"`
}

// WorkSchedule is the single, clinic-wide schedule used to judge lateness and absence.
// @Description Global work schedule
type WorkSchedule struct {
	Start        string `json:"start" example:"08:00"`
	End          string `json:"end" example:"17:00"`
	GraceMinutes int    `json:"grace_minutes" example:"15"`
	// WorkDays uses Go's time.Weekday numbering: 0=Sunday ... 6=Saturday.
	WorkDays []int `json:"work_days"`
}

// DefaultWorkSchedule returns the schedule, honouring optional overrides:
// HR_WORK_START, HR_WORK_END (HH:MM), HR_GRACE_MINUTES, HR_WORK_DAYS (e.g. "1,2,3,4,5,6").
func DefaultWorkSchedule() WorkSchedule {
	s := WorkSchedule{Start: "08:00", End: "17:00", GraceMinutes: 15, WorkDays: []int{1, 2, 3, 4, 5, 6}}
	if v := strings.TrimSpace(os.Getenv("HR_WORK_START")); v != "" {
		if _, err := ParseClock(v); err == nil {
			s.Start = v
		}
	}
	if v := strings.TrimSpace(os.Getenv("HR_WORK_END")); v != "" {
		if _, err := ParseClock(v); err == nil {
			s.End = v
		}
	}
	if v := strings.TrimSpace(os.Getenv("HR_GRACE_MINUTES")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			s.GraceMinutes = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("HR_WORK_DAYS")); v != "" {
		var days []int
		for _, part := range strings.Split(v, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(part))
			if err == nil && n >= 0 && n <= 6 {
				days = append(days, n)
			}
		}
		if len(days) > 0 {
			s.WorkDays = days
		}
	}
	return s
}

// IsWorkDay reports whether the date falls on a scheduled work day.
func (s WorkSchedule) IsWorkDay(d time.Time) bool {
	wd := int(d.Weekday())
	for _, w := range s.WorkDays {
		if w == wd {
			return true
		}
	}
	return false
}

// CountWorkDays counts scheduled work days in [start, end], inclusive.
func (s WorkSchedule) CountWorkDays(start, end time.Time) int {
	n := 0
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		if s.IsWorkDay(d) {
			n++
		}
	}
	return n
}

// ParseClock converts "HH:MM" (or "H:MM") into minutes since midnight.
func ParseClock(v string) (int, error) {
	parts := strings.Split(strings.TrimSpace(v), ":")
	if len(parts) != 2 || len(parts[1]) != 2 {
		return 0, fmt.Errorf("invalid time %q: must be HH:MM", v)
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, fmt.Errorf("invalid time %q: must be HH:MM", v)
	}
	return h*60 + m, nil
}

// NormalizePunches validates, de-duplicates and sorts punch times, returning HH:MM strings.
func NormalizePunches(raw []string) ([]string, error) {
	seen := map[int]bool{}
	mins := make([]int, 0, len(raw))
	for _, p := range raw {
		if strings.TrimSpace(p) == "" {
			continue
		}
		m, err := ParseClock(p)
		if err != nil {
			return nil, err
		}
		if !seen[m] {
			seen[m] = true
			mins = append(mins, m)
		}
	}
	sort.Ints(mins)
	out := make([]string, len(mins))
	for i, m := range mins {
		out[i] = fmt.Sprintf("%02d:%02d", m/60, m%60)
	}
	return out, nil
}

// NewAttendance builds an attendance row from normalized punches.
// The first punch is the check-in; the last is the check-out when there are two or more.
func NewAttendance(employeeID uint, date string, punches []string, source string) Attendance {
	a := Attendance{EmployeeID: employeeID, Date: date, Punches: strings.Join(punches, ","), Source: source}
	if len(punches) > 0 {
		a.CheckIn = punches[0]
	}
	if len(punches) > 1 {
		a.CheckOut = punches[len(punches)-1]
	}
	return a
}

// AttendanceSummary is one employee's recap for a period.
// @Description Per-employee attendance recap
type AttendanceSummary struct {
	EmployeeID        uint   `json:"employee_id" example:"1"`
	FullName          string `json:"full_name" example:"Eric"`
	Position          string `json:"position" example:"Terapis"`
	FingerprintID     *int   `json:"fingerprint_id" example:"3"`
	WorkDays          int    `json:"work_days" example:"26"`
	PresentDays       int    `json:"present_days" example:"24"`
	LateCount         int    `json:"late_count" example:"2"`
	LateMinutes       int    `json:"late_minutes" example:"35"`
	EarlyLeaveCount   int    `json:"early_leave_count" example:"1"`
	EarlyLeaveMinutes int    `json:"early_leave_minutes" example:"20"`
	IncompleteCount   int    `json:"incomplete_count" example:"3"`
	WorkMinutes       int    `json:"work_minutes" example:"12000"`
	AnnualLeaveDays   int    `json:"annual_leave_days" example:"1"`
	SickLeaveDays     int    `json:"sick_leave_days" example:"0"`
	UnpaidLeaveDays   int    `json:"unpaid_leave_days" example:"0"`
	AbsentDays        int    `json:"absent_days" example:"1"`
}

// AttendanceSummaryResponse is the recap for all employees in a period.
// @Description Attendance recap response
type AttendanceSummaryResponse struct {
	StartDate string              `json:"start_date" example:"2026-11-01"`
	EndDate   string              `json:"end_date" example:"2026-11-30"`
	Schedule  WorkSchedule        `json:"schedule"`
	Employees []AttendanceSummary `json:"employees"`
}

// SummarizeAttendance computes one employee's recap over [start, end].
// Work days before the employee joined or after asOf (normally today) are not counted,
// so a month in progress does not show future days as absences.
func SummarizeAttendance(emp Employee, records []Attendance, leaves []Leave, start, end, asOf time.Time, s WorkSchedule) AttendanceSummary {
	sum := AttendanceSummary{EmployeeID: emp.ID, FullName: emp.FullName, Position: emp.Position, FingerprintID: emp.FingerprintID}

	startMin, _ := ParseClock(s.Start)
	endMin, _ := ParseClock(s.End)

	present := map[string]bool{}
	for _, a := range records {
		present[a.Date] = true
		sum.PresentDays++
		// Punches on days off count as presence and hours, but are not judged
		// against the schedule.
		d, errDate := time.Parse(DateLayout, a.Date)
		judged := errDate == nil && s.IsWorkDay(d)
		in, errIn := ParseClock(a.CheckIn)
		if judged && errIn == nil && in > startMin+s.GraceMinutes {
			sum.LateCount++
			sum.LateMinutes += in - startMin
		}
		if a.CheckOut == "" {
			sum.IncompleteCount++
			continue
		}
		out, errOut := ParseClock(a.CheckOut)
		if errOut != nil {
			continue
		}
		if judged && out < endMin {
			sum.EarlyLeaveCount++
			sum.EarlyLeaveMinutes += endMin - out
		}
		if errIn == nil && out > in {
			sum.WorkMinutes += out - in
		}
	}

	leaveType := map[string]string{}
	for _, l := range leaves {
		ls, err1 := time.Parse(DateLayout, l.StartDate)
		le, err2 := time.Parse(DateLayout, l.EndDate)
		if err1 != nil || err2 != nil {
			continue
		}
		for d := maxTime(ls, start); !d.After(minTime(le, end)); d = d.AddDate(0, 0, 1) {
			if s.IsWorkDay(d) {
				leaveType[d.Format(DateLayout)] = l.Type
			}
		}
	}
	for _, t := range leaveType {
		switch t {
		case LeaveTypeAnnual:
			sum.AnnualLeaveDays++
		case LeaveTypeSick:
			sum.SickLeaveDays++
		case LeaveTypeUnpaid:
			sum.UnpaidLeaveDays++
		}
	}

	countFrom := start
	if joined, err := time.Parse(DateLayout, emp.JoinedDate); err == nil && joined.After(countFrom) {
		countFrom = joined
	}
	countTo := minTime(end, asOf)
	for d := countFrom; !d.After(countTo); d = d.AddDate(0, 0, 1) {
		if !s.IsWorkDay(d) {
			continue
		}
		sum.WorkDays++
		key := d.Format(DateLayout)
		if !present[key] && leaveType[key] == "" {
			sum.AbsentDays++
		}
	}
	return sum
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
