package model

import (
	"time"

	"gorm.io/gorm"
)

// Session represents a user session.
type Session struct {
	gorm.Model
	// Signed JWTs carry the email (up to 100 chars) and a random token ID,
	// so they can run past 300 characters; a shorter column makes MySQL
	// reject the session insert and every login fails.
	SessionToken string    `gorm:"type:varchar(512);unique;not null"`
	UserID       uint      `gorm:"not null"` // assume session is linked to a user
	ExpiresAt    time.Time `gorm:"not null"`
	ClientIP     string    `gorm:"not null"`
	Browser      string    `gorm:"not null"`
}
