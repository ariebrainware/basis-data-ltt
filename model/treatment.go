package model

import (
	"gorm.io/gorm"
)

// Treatment represents a treatment entity
// @Description Treatment information
type Treatment struct {
	gorm.Model
	TreatmentDate string `json:"treatment_date" gorm:"size:191;not null;index" example:"2025-01-15"`
	PatientCode   string `json:"patient_code" gorm:"size:191;not null;index" example:"J001"`
	TherapistID   uint   `json:"therapist_id" gorm:"not null;index" example:"1"`
	Issues        string `json:"issues" gorm:"not null" example:"Back pain"`
	Treatment     string `json:"treatment" gorm:"not null" example:"Massage therapy,Exercise"`
	Remarks       string `json:"remarks" example:"Patient showed improvement"`
	NextVisit     string `json:"next_visit" gorm:"not null" example:"2025-01-22"`
}

// TransactionRequest represents transaction data sent together with treatment creation.
// @Description Transaction information for treatment creation
type TransactionRequest struct {
	Remarks       string `json:"remarks,omitempty" example:"Urgent handling fee"`
	PaymentMethod string `json:"payment_method,omitempty" example:"cash"`
	PaymentStatus string `json:"payment_status,omitempty" example:"unpaid"`
}

// TreatementRequest represents a treatment request
// @Description Treatment request information
type TreatementRequest struct {
	TreatmentDate string             `json:"treatment_date" example:"2025-01-15"`
	PatientCode   string             `json:"patient_code" example:"J001"`
	TherapistID   uint               `json:"therapist_id" example:"1"`
	Issues        string             `json:"issues" example:"Back pain"`
	Treatment     []string           `json:"treatment,omitempty" example:"Massage therapy,Exercise"`
	Remarks       string             `json:"remarks,omitempty" example:"Patient showed improvement"`
	NextVisit     string             `json:"next_visit,omitempty" example:"2025-01-22"`
	Transaction   TransactionRequest `json:"transaction"`
}

// ListTreatementResponse represents a treatment list response
// @Description Treatment list response information
type ListTreatementResponse struct {
	Treatment
	TherapistName  string `json:"therapist_name" gorm:"column:therapist_name" example:"Dr. John Smith"`
	PatientName    string `json:"patient_name" gorm:"column:patient_name" example:"John Doe"`
	Gender         string `json:"gender" gorm:"column:gender" example:"Male"`
	Age            int    `json:"age" gorm:"column:age" example:"30"`
	Price          int64  `json:"price" gorm:"column:price" example:"250000"`
	HealthHistory  string `json:"health_history" gorm:"column:health_history" example:"Diabetes,Hypertension"`
	SurgeryHistory string `json:"surgery_history" gorm:"column:surgery_history" example:"Appendectomy 2020"`
	AttachmentPath string `json:"attachment_path" gorm:"column:attachment_path" example:"uploads/attachments/172468112_file.pdf"`
	// TherapistNightShift is read from the therapists table to work out the night session bonus.
	TherapistNightShift bool `json:"-" gorm:"column:therapist_night_shift"`
	// IsNightSession is true when a night-shift therapist held the treatment at or after 17:00.
	IsNightSession bool `json:"is_night_session" gorm:"-" example:"false"`
	// NightSessionBonus is the extra commission this treatment earns the therapist.
	NightSessionBonus int64 `json:"night_session_bonus" gorm:"-" example:"0"`
}

// ApplyNightSession fills IsNightSession and NightSessionBonus from the treatment time.
func (r *ListTreatementResponse) ApplyNightSession() {
	r.IsNightSession, r.NightSessionBonus = NightSessionBonusFor(r.TreatmentDate, r.TherapistNightShift)
}
