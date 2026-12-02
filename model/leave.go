package model

import (
	"time"

	"gorm.io/gorm"
)

// Leave types.
const (
	LeaveTypeAnnual = "annual"
	LeaveTypeSick   = "sick"
	LeaveTypeUnpaid = "unpaid"
)

// AnnualLeaveQuota is the yearly annual-leave entitlement in work days.
const AnnualLeaveQuota = 12

// AnnualLeaveEligibilityMonths is the continuous service required before annual leave can be taken.
const AnnualLeaveEligibilityMonths = 12

// IsValidLeaveType reports whether t is a supported leave type.
func IsValidLeaveType(t string) bool {
	return t == LeaveTypeAnnual || t == LeaveTypeSick || t == LeaveTypeUnpaid
}

// Leave is a recorded leave (cuti) for an employee over an inclusive date range.
// @Description Employee leave record
type Leave struct {
	gorm.Model
	EmployeeID uint   `json:"employee_id" gorm:"column:employee_id;not null;index" example:"1"`
	Type       string `json:"type" gorm:"column:type;size:20;not null;index" example:"annual"`
	StartDate  string `json:"start_date" gorm:"column:start_date;size:10;not null;index" example:"2026-11-10"`
	EndDate    string `json:"end_date" gorm:"column:end_date;size:10;not null;index" example:"2026-11-11"`
	// Days is the number of scheduled work days the leave covers.
	Days   int    `json:"days" gorm:"column:days;not null" example:"2"`
	Reason string `json:"reason" gorm:"column:reason;type:text" example:"Family event"`
}

// CreateLeaveRequest is the payload to record a leave.
// @Description Leave creation payload
type CreateLeaveRequest struct {
	EmployeeID uint   `json:"employee_id" binding:"required" example:"1"`
	Type       string `json:"type" binding:"required" example:"annual"`
	StartDate  string `json:"start_date" binding:"required" example:"2026-11-10"`
	EndDate    string `json:"end_date" binding:"required" example:"2026-11-11"`
	Reason     string `json:"reason" binding:"omitempty,max=1000" example:"Family event"`
}

// UpdateLeaveRequest is the payload to change a leave.
// @Description Leave update payload
type UpdateLeaveRequest struct {
	Type      *string `json:"type" example:"sick"`
	StartDate *string `json:"start_date" example:"2026-11-10"`
	EndDate   *string `json:"end_date" example:"2026-11-11"`
	Reason    *string `json:"reason" binding:"omitempty,max=1000" example:"Flu"`
}

// LeaveWithEmployee is a leave row joined with the employee's name for listing.
// @Description Leave record with employee name
type LeaveWithEmployee struct {
	Leave
	EmployeeName string `json:"employee_name" example:"Eric"`
}

// LeaveBalance is one employee's annual leave position for a year.
// @Description Annual leave balance
type LeaveBalance struct {
	EmployeeID   uint   `json:"employee_id" example:"1"`
	FullName     string `json:"full_name" example:"Eric"`
	Year         int    `json:"year" example:"2026"`
	Eligible     bool   `json:"eligible" example:"true"`
	EligibleFrom string `json:"eligible_from" example:"2026-02-13"`
	Quota        int    `json:"quota" example:"12"`
	Used         int    `json:"used" example:"3"`
	Remaining    int    `json:"remaining" example:"9"`
	SickDays     int    `json:"sick_days" example:"1"`
	UnpaidDays   int    `json:"unpaid_days" example:"0"`
}

// AnnualLeaveEligibleFrom returns the date annual leave becomes available, or ok=false when
// the joined date cannot be parsed (eligibility is then not enforced).
func AnnualLeaveEligibleFrom(joinedDate string) (time.Time, bool) {
	joined, err := time.Parse(DateLayout, joinedDate)
	if err != nil {
		return time.Time{}, false
	}
	return joined.AddDate(0, AnnualLeaveEligibilityMonths, 0), true
}

// ComputeLeaveBalance builds the balance for one employee and year from that year's leaves.
// Leaves are attributed to the year of their start date. The quota is granted for a year
// once the employee becomes eligible on or before 31 December of that year.
func ComputeLeaveBalance(emp Employee, year int, leaves []Leave) LeaveBalance {
	b := LeaveBalance{EmployeeID: emp.ID, FullName: emp.FullName, Year: year, Eligible: true}
	if from, ok := AnnualLeaveEligibleFrom(emp.JoinedDate); ok {
		b.EligibleFrom = from.Format(DateLayout)
		yearEnd := time.Date(year, 12, 31, 0, 0, 0, 0, time.UTC)
		b.Eligible = !from.After(yearEnd)
	}
	if b.Eligible {
		b.Quota = AnnualLeaveQuota
	}
	for _, l := range leaves {
		switch l.Type {
		case LeaveTypeAnnual:
			b.Used += l.Days
		case LeaveTypeSick:
			b.SickDays += l.Days
		case LeaveTypeUnpaid:
			b.UnpaidDays += l.Days
		}
	}
	b.Remaining = b.Quota - b.Used
	if b.Remaining < 0 {
		b.Remaining = 0
	}
	return b
}
