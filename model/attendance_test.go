package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func day(s string) time.Time {
	t, _ := time.Parse(DateLayout, s)
	return t
}

func testSchedule() WorkSchedule {
	return WorkSchedule{Start: "08:00", End: "17:00", GraceMinutes: 15, WorkDays: []int{1, 2, 3, 4, 5, 6}}
}

func TestParseClock(t *testing.T) {
	m, err := ParseClock("08:05")
	require.NoError(t, err)
	assert.Equal(t, 485, m)

	m, err = ParseClock("7:46")
	require.NoError(t, err)
	assert.Equal(t, 466, m)

	for _, bad := range []string{"", "8", "24:00", "08:60", "08:5", "ab:cd"} {
		_, err := ParseClock(bad)
		assert.Error(t, err, bad)
	}
}

func TestNormalizePunches(t *testing.T) {
	out, err := NormalizePunches([]string{"17:20", "8:00", "", "08:00", "12:01"})
	require.NoError(t, err)
	assert.Equal(t, []string{"08:00", "12:01", "17:20"}, out)

	_, err = NormalizePunches([]string{"25:00"})
	assert.Error(t, err)
}

func TestNewAttendance(t *testing.T) {
	a := NewAttendance(1, "2026-11-02", []string{"08:00", "12:00", "17:20"}, AttendanceSourceFingerprint)
	assert.Equal(t, "08:00", a.CheckIn)
	assert.Equal(t, "17:20", a.CheckOut)
	assert.Equal(t, "08:00,12:00,17:20", a.Punches)

	single := NewAttendance(1, "2026-11-02", []string{"08:15"}, AttendanceSourceFingerprint)
	assert.Equal(t, "08:15", single.CheckIn)
	assert.Empty(t, single.CheckOut)
}

func TestSummarizeAttendance(t *testing.T) {
	emp := Employee{FullName: "Eric", Position: "Terapis", JoinedDate: "2024-01-01"}
	emp.ID = 7
	// Week of Sun 2026-11-01 .. Sat 2026-11-07: 6 work days (Mon-Sat).
	records := []Attendance{
		NewAttendance(7, "2026-11-01", []string{"09:00", "15:00"}, AttendanceSourceFingerprint), // Sunday: present and hours count, not judged late/early
		NewAttendance(7, "2026-11-02", []string{"08:00", "17:20"}, AttendanceSourceFingerprint), // on time
		NewAttendance(7, "2026-11-03", []string{"08:15", "17:00"}, AttendanceSourceFingerprint), // within grace
		NewAttendance(7, "2026-11-04", []string{"08:30", "16:40"}, AttendanceSourceFingerprint), // late 30, early 20
		NewAttendance(7, "2026-11-05", []string{"08:05"}, AttendanceSourceFingerprint),          // incomplete
	}
	leaves := []Leave{{EmployeeID: 7, Type: LeaveTypeSick, StartDate: "2026-11-06", EndDate: "2026-11-06", Days: 1}}

	s := SummarizeAttendance(emp, records, leaves, day("2026-11-01"), day("2026-11-07"), day("2026-12-01"), testSchedule())

	assert.Equal(t, 6, s.WorkDays)
	assert.Equal(t, 5, s.PresentDays)
	assert.Equal(t, 1, s.LateCount)
	assert.Equal(t, 30, s.LateMinutes)
	assert.Equal(t, 1, s.EarlyLeaveCount)
	assert.Equal(t, 20, s.EarlyLeaveMinutes)
	assert.Equal(t, 1, s.IncompleteCount)
	assert.Equal(t, 360+560+525+490, s.WorkMinutes)
	assert.Equal(t, 1, s.SickLeaveDays)
	// Sat 2026-11-07 has no record and no leave.
	assert.Equal(t, 1, s.AbsentDays)
}

func TestSummarizeAttendance_StopsAtAsOfAndJoinedDate(t *testing.T) {
	emp := Employee{FullName: "New", JoinedDate: "2026-11-04"}
	emp.ID = 1
	s := SummarizeAttendance(emp, nil, nil, day("2026-11-01"), day("2026-11-30"), day("2026-11-06"), testSchedule())
	// Counted days: Wed 4, Thu 5, Fri 6.
	assert.Equal(t, 3, s.WorkDays)
	assert.Equal(t, 3, s.AbsentDays)
}

func TestComputeLeaveBalance(t *testing.T) {
	emp := Employee{FullName: "Fara", JoinedDate: "2025-02-13"}
	emp.ID = 3
	leaves := []Leave{
		{Type: LeaveTypeAnnual, Days: 2},
		{Type: LeaveTypeAnnual, Days: 3},
		{Type: LeaveTypeSick, Days: 1},
		{Type: LeaveTypeUnpaid, Days: 4},
	}
	b := ComputeLeaveBalance(emp, 2026, leaves)
	assert.True(t, b.Eligible)
	assert.Equal(t, "2026-02-13", b.EligibleFrom)
	assert.Equal(t, 12, b.Quota)
	assert.Equal(t, 5, b.Used)
	assert.Equal(t, 7, b.Remaining)
	assert.Equal(t, 1, b.SickDays)
	assert.Equal(t, 4, b.UnpaidDays)

	notYet := ComputeLeaveBalance(emp, 2025, nil)
	assert.False(t, notYet.Eligible)
	assert.Equal(t, 0, notYet.Quota)
}

func TestDefaultWorkScheduleEnvOverrides(t *testing.T) {
	t.Setenv("HR_WORK_START", "09:00")
	t.Setenv("HR_WORK_END", "bad")
	t.Setenv("HR_GRACE_MINUTES", "5")
	t.Setenv("HR_WORK_DAYS", "1,2,3,4,5")
	s := DefaultWorkSchedule()
	assert.Equal(t, "09:00", s.Start)
	assert.Equal(t, "17:00", s.End)
	assert.Equal(t, 5, s.GraceMinutes)
	assert.Equal(t, []int{1, 2, 3, 4, 5}, s.WorkDays)
	assert.Equal(t, 5, s.CountWorkDays(day("2026-11-01"), day("2026-11-07")))
}
