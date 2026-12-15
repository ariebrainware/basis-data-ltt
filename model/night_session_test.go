package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTreatmentClockMinutes(t *testing.T) {
	cases := []struct {
		in     string
		want   int
		wantOK bool
	}{
		{"2026-03-10 17:00", 17 * 60, true},
		{"2026-03-10 16:59", 16*60 + 59, true},
		{"2026-03-10 9:30", 9*60 + 30, true},
		{"2025-06-09 15:33:11.827", 15*60 + 33, true},
		{"2026-08-16 jam 21.00", 21 * 60, true},
		{"2024-08-2415:00", 15 * 60, true},
		{"2026-01-28T18:45:00", 18*60 + 45, true},
		{" 09:00", 9 * 60, true},
		{"2026-03-10", 0, false},
		{"", 0, false},
		{"2026-03-10 25:00", 0, false},
	}
	for _, tc := range cases {
		got, ok := TreatmentClockMinutes(tc.in)
		assert.Equal(t, tc.wantOK, ok, tc.in)
		assert.Equal(t, tc.want, got, tc.in)
	}
}

func TestNightSessionBonusFor(t *testing.T) {
	night, bonus := NightSessionBonusFor("2026-03-10 17:00", true)
	assert.True(t, night)
	assert.Equal(t, int64(50000), bonus)

	night, bonus = NightSessionBonusFor("2026-03-10 19:30", false)
	assert.False(t, night, "therapists not on the night shift earn no bonus")
	assert.Zero(t, bonus)

	night, bonus = NightSessionBonusFor("2026-03-10 16:59", true)
	assert.False(t, night)
	assert.Zero(t, bonus)

	night, bonus = NightSessionBonusFor("2025-12-31 19:00", true)
	assert.False(t, night, "the bonus starts on 2026-01-01")
	assert.Zero(t, bonus)

	night, bonus = NightSessionBonusFor("2026-01-01 17:30", true)
	assert.True(t, night)
	assert.Equal(t, int64(50000), bonus)

	night, bonus = NightSessionBonusFor("2026-03-10", true)
	assert.False(t, night, "a date without a time is not a night session")
	assert.Zero(t, bonus)
}

func TestTagDefaultNightShiftTherapists(t *testing.T) {
	db := setupTestDB(t, "night_shift", &Therapist{})
	names := []string{"Afrizal Ardiansyah", "Eric Jonathan Widjaja", "Nofianto Lee", "Erica Smith", "Eddy Lee"}
	for _, n := range names {
		assert.NoError(t, db.Create(&Therapist{FullName: n}).Error)
	}

	assert.NoError(t, TagDefaultNightShiftTherapists(db))

	var tagged []string
	assert.NoError(t, db.Model(&Therapist{}).Where("night_shift = ?", true).Order("id").Pluck("full_name", &tagged).Error)
	assert.Equal(t, []string{"Afrizal Ardiansyah", "Eric Jonathan Widjaja", "Nofianto Lee"}, tagged)
}
