package model

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// Role ID constants.
//
//   - RoleAdmin is the master account with full access.
//   - RoleFrontDesk handles the front desk: registering patients and
//     creating treatment sessions.
//   - RoleBackOffice handles finance and operations: pricing, stock,
//     transactions, expenses and HR.
const (
	RoleAdmin     uint32 = 1
	RoleUser      uint32 = 2
	RoleTherapist uint32 = 3
	// IDs 4 and 5 are already used by legacy roles in existing databases,
	// so the staff roles start at 6.
	RoleFrontDesk  uint32 = 6
	RoleBackOffice uint32 = 7
)

type Role struct {
	gorm.Model
	Name string `gorm:"type:varchar(100);not null" json:"name"`
}

// seededRoles lists every role with the ID its constant expects. Permission
// checks compare role IDs, so the ID is what matters, not the name.
var seededRoles = []Role{
	{Model: gorm.Model{ID: uint(RoleAdmin)}, Name: "Admin"},
	{Model: gorm.Model{ID: uint(RoleUser)}, Name: "User"},
	{Model: gorm.Model{ID: uint(RoleTherapist)}, Name: "Therapist"},
	{Model: gorm.Model{ID: uint(RoleFrontDesk)}, Name: "Front Desk"},
	{Model: gorm.Model{ID: uint(RoleBackOffice)}, Name: "Back Office"},
}

// legacyRoleIDs are roles that existing databases created with their own
// names (e.g. "super_admin" for ID 1). Their names are left as they are.
var legacyRoleIDs = map[uint]bool{
	uint(RoleAdmin):     true,
	uint(RoleUser):      true,
	uint(RoleTherapist): true,
}

// IsAssignableRole reports whether roleID is a role an admin may assign to a
// user account.
func IsAssignableRole(roleID uint32) bool {
	for _, r := range seededRoles {
		if uint32(r.ID) == roleID {
			return true
		}
	}
	return false
}

// SeedRoles makes sure a role row exists for every role ID the code uses.
// Existing rows are never renamed or moved. It fails only when a staff role's
// ID is already taken by a different role, since that role's users would
// silently get the wrong permissions.
func SeedRoles(db *gorm.DB) error {
	for _, role := range seededRoles {
		var existing Role
		err := db.Unscoped().Where("id = ?", role.ID).First(&existing).Error
		if err == nil {
			if !legacyRoleIDs[role.ID] && !strings.EqualFold(existing.Name, role.Name) {
				return fmt.Errorf("role id %d is %q, expected %q", role.ID, existing.Name, role.Name)
			}
			continue
		}
		if err != gorm.ErrRecordNotFound {
			return err
		}
		r := role
		if err := db.Create(&r).Error; err != nil {
			return fmt.Errorf("failed to seed role %s: %w", role.Name, err)
		}
	}
	return nil
}
