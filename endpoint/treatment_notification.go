package endpoint

import (
	"errors"
	"log"
	"strconv"

	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/queue"
	"gorm.io/gorm"
)

const treatmentCreatedTemplate = "treatment.created"

// notifyTreatmentCreated tells the therapist about a new treatment through
// ltt-queue. Call it after the treatment is committed. Failures are only
// logged. The payload leaves out patient and health details on purpose.
func notifyTreatmentCreated(db *gorm.DB, treatment *model.Treatment) {
	if !queue.Enabled() {
		return
	}
	userID, err := userIDForTherapist(db, treatment.TherapistID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return // the therapist has no user account to notify
	}
	if err != nil {
		log.Printf("failed to find user of therapist %d for notification: %v", treatment.TherapistID, err)
		return
	}
	queue.Notify(queue.Notification{
		UserID:     userID,
		TemplateID: treatmentCreatedTemplate,
		Payload: map[string]string{
			"treatment_id":   strconv.FormatUint(uint64(treatment.ID), 10),
			"treatment_date": treatment.TreatmentDate,
		},
	})
}

// userIDForTherapist is the reverse of therapistIDForUser. It returns
// gorm.ErrRecordNotFound when the therapist has no active user account.
func userIDForTherapist(db *gorm.DB, therapistID uint) (uint, error) {
	var user model.User
	err := db.Select("users.id").
		Joins("JOIN therapists ON therapists.email = users.email AND therapists.deleted_at IS NULL").
		Where("therapists.id = ? AND users.role_id = ? AND users.deactivated_at IS NULL", therapistID, model.RoleTherapist).
		First(&user).Error
	return user.ID, err
}
