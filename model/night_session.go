package model

import (
	"log"
	"regexp"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// NightSessionBonus is the extra commission (IDR) a night-shift therapist earns
// for every treatment held at or after NightSessionStartMinutes.
const NightSessionBonus int64 = 50000

// NightSessionStartMinutes is the clock time (minutes since midnight) from which
// a treatment counts as a night session: 17:00.
const NightSessionStartMinutes = 17 * 60

// NightSessionBonusStartDate is the first treatment date that earns the bonus.
const NightSessionBonusStartDate = "2026-01-01"

// DefaultNightShiftTherapists are the name tokens of the therapists who take
// night sessions when the night_shift column is first introduced.
var DefaultNightShiftTherapists = []string{"afrizal", "eric", "nofianto"}

var (
	leadingDatePattern = regexp.MustCompile(`^\s*\d{4}-\d{1,2}-\d{1,2}`)
	isoDatePattern     = regexp.MustCompile(`^\s*(\d{4}-\d{2}-\d{2})`)
	clockPattern       = regexp.MustCompile(`(\d{1,2})[:.](\d{2})`)
)

// TreatmentClockMinutes extracts the time of day from a treatment_date value.
// treatment_date is free text that usually reads "YYYY-MM-DD HH:MM", but older
// rows also contain variants such as "2026-08-16 jam 21.00" or a seconds part.
// It returns false when no valid HH:MM (or HH.MM) can be found.
func TreatmentClockMinutes(treatmentDate string) (int, bool) {
	rest := leadingDatePattern.ReplaceAllString(treatmentDate, "")
	m := clockPattern.FindStringSubmatch(rest)
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	if h > 23 || min > 59 {
		return 0, false
	}
	return h*60 + min, true
}

// IsNightSessionTime reports whether a treatment_date falls at or after 17:00.
func IsNightSessionTime(treatmentDate string) bool {
	mins, ok := TreatmentClockMinutes(treatmentDate)
	return ok && mins >= NightSessionStartMinutes
}

// NightSessionBonusFor returns whether a treatment is a night session and the
// bonus it earns. Only therapists tagged for the night shift earn the bonus, and
// only for treatments dated on or after NightSessionBonusStartDate.
func NightSessionBonusFor(treatmentDate string, therapistNightShift bool) (bool, int64) {
	if !therapistNightShift || !IsNightSessionTime(treatmentDate) {
		return false, 0
	}
	m := isoDatePattern.FindStringSubmatch(treatmentDate)
	if m == nil || m[1] < NightSessionBonusStartDate {
		return false, 0
	}
	return true, NightSessionBonus
}

// matchesNightShiftName reports whether any word of fullName equals one of tokens.
func matchesNightShiftName(fullName string, tokens []string) bool {
	words := strings.FieldsFunc(strings.ToLower(fullName), func(r rune) bool {
		return r < 'a' || r > 'z'
	})
	for _, w := range words {
		for _, t := range tokens {
			if w == t {
				return true
			}
		}
	}
	return false
}

// TagDefaultNightShiftTherapists marks the default night-shift therapists.
// Call it once, right after the night_shift column is added, so admins can
// change the flag later without startup overriding them.
func TagDefaultNightShiftTherapists(db *gorm.DB) error {
	var therapists []Therapist
	if err := db.Select("id", "full_name").Find(&therapists).Error; err != nil {
		return err
	}
	for _, t := range therapists {
		if !matchesNightShiftName(t.FullName, DefaultNightShiftTherapists) {
			continue
		}
		if err := db.Model(&Therapist{}).Where("id = ?", t.ID).Update("night_shift", true).Error; err != nil {
			return err
		}
		log.Printf("Tagged therapist %d (%s) for night shift", t.ID, t.FullName)
	}
	return nil
}
