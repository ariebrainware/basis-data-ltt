package endpoint

import (
	"fmt"

	"github.com/ariebrainware/basis-data-ltt/middleware"
	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Therapist access rule: a therapist edits only the treatments assigned to
// them, and sees the patients they have treated together with those
// patients' full treatment history (including sessions by other therapists).

// therapistIDForUser returns the therapist record linked to a user account.
func therapistIDForUser(db *gorm.DB, userID uint) (uint, error) {
	var therapistID uint
	err := db.Table("therapists").
		Select("therapists.id").
		Joins("JOIN users ON users.email = therapists.email AND users.deleted_at IS NULL").
		Where("users.id = ? AND users.role_id = ? AND therapists.deleted_at IS NULL", userID, model.RoleTherapist).
		Limit(1).
		Scan(&therapistID).Error
	if err != nil {
		return 0, fmt.Errorf("failed to resolve therapist for user: %w", err)
	}
	if therapistID == 0 {
		return 0, fmt.Errorf("therapist not found for session")
	}
	return therapistID, nil
}

// callerTherapistID reports whether the caller has the Therapist role and, if
// so, which therapist record they are. It reads the authenticated user from
// the request context, so it works for header and cookie sessions alike.
func callerTherapistID(c *gin.Context, db *gorm.DB) (therapistID uint, isTherapist bool, err error) {
	roleID, ok := middleware.GetRoleID(c)
	if !ok || roleID != model.RoleTherapist {
		return 0, false, nil
	}
	userID, ok := middleware.GetUserID(c)
	if !ok {
		return 0, true, fmt.Errorf("session not found")
	}
	id, err := therapistIDForUser(db, userID)
	return id, true, err
}

// therapistHasTreatedPatient reports whether the therapist has a treatment
// with the given patient.
func therapistHasTreatedPatient(db *gorm.DB, therapistID uint, patientCode string) (bool, error) {
	if patientCode == "" {
		return false, nil
	}
	var count int64
	err := db.Session(&gorm.Session{NewDB: true}).
		Model(&model.Treatment{}).
		Where("therapist_id = ? AND patient_code = ?", therapistID, patientCode).
		Count(&count).Error
	return count > 0, err
}
