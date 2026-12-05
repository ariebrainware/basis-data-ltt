package model

import (
	"time"

	"gorm.io/gorm"
)

type User struct {
	gorm.Model
	Name           string `gorm:"type:varchar(100);not null" json:"name"`
	Email          string `gorm:"type:varchar(100);uniqueIndex;not null" json:"email"`
	Password       string `gorm:"type:varchar(255);not null" json:"-"`
	PasswordSalt   string `gorm:"type:varchar(64);not null" json:"-"`
	RoleID         uint32 `gorm:"type:int(32);not null" json:"role_id"`
	FailedAttempts uint   `gorm:"type:int;default:0" json:"-"`
	LockedUntil    *int64 `gorm:"type:bigint;default:null" json:"-"`
	// DeactivatedAt is set when an admin deactivates the account. A
	// deactivated user cannot log in; nil means the account is active.
	DeactivatedAt *time.Time `gorm:"default:null" json:"deactivated_at"`
	// MustChangePassword is set while the account uses the shared default
	// password. Until the user picks a new one, the API only allows the
	// requests needed to change it.
	MustChangePassword bool `gorm:"not null;default:false" json:"must_change_password"`
}
