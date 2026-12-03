package model

import (
	"fmt"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestSeedRolesCreatesRoles(t *testing.T) {
	dsn := fmt.Sprintf("file:testdb_role_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite in-memory DB: %v", err)
	}

	if err := db.AutoMigrate(&Role{}); err != nil {
		t.Fatalf("failed to auto migrate: %v", err)
	}

	if err := SeedRoles(db); err != nil {
		t.Fatalf("SeedRoles returned error: %v", err)
	}

	var count int64
	if err := db.Model(&Role{}).Count(&count).Error; err != nil {
		t.Fatalf("failed to count roles: %v", err)
	}
	if count < 3 {
		t.Fatalf("expected at least 3 seeded roles, got %d", count)
	}
}

func TestSeedRolesUsesFixedIDs(t *testing.T) {
	dsn := fmt.Sprintf("file:testdb_role_ids_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite in-memory DB: %v", err)
	}
	if err := db.AutoMigrate(&Role{}); err != nil {
		t.Fatalf("failed to auto migrate: %v", err)
	}
	// Seeding twice must be idempotent.
	for i := 0; i < 2; i++ {
		if err := SeedRoles(db); err != nil {
			t.Fatalf("SeedRoles run %d returned error: %v", i+1, err)
		}
	}

	want := map[uint32]string{
		RoleAdmin:      "Admin",
		RoleUser:       "User",
		RoleTherapist:  "Therapist",
		RoleFrontDesk:  "Front Desk",
		RoleBackOffice: "Back Office",
	}
	for id, name := range want {
		var r Role
		if err := db.First(&r, id).Error; err != nil {
			t.Fatalf("role %d not found: %v", id, err)
		}
		if r.Name != name {
			t.Fatalf("role %d: got name %q, want %q", id, r.Name, name)
		}
		if !IsAssignableRole(id) {
			t.Fatalf("role %d should be assignable", id)
		}
	}
	if IsAssignableRole(99) {
		t.Fatalf("role 99 should not be assignable")
	}
}

// Existing databases have legacy role rows (e.g. dev: 1 super_admin, 2 admin,
// 3 therapist, 4 User, 5 finance). Seeding must keep them and add the staff
// roles at their own IDs.
func TestSeedRolesKeepsLegacyRoles(t *testing.T) {
	dsn := fmt.Sprintf("file:testdb_role_legacy_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite in-memory DB: %v", err)
	}
	if err := db.AutoMigrate(&Role{}); err != nil {
		t.Fatalf("failed to auto migrate: %v", err)
	}
	legacy := []Role{
		{Model: gorm.Model{ID: 1}, Name: "super_admin"},
		{Model: gorm.Model{ID: 2}, Name: "admin"},
		{Model: gorm.Model{ID: 3}, Name: "therapist"},
		{Model: gorm.Model{ID: 4}, Name: "User"},
		{Model: gorm.Model{ID: 5}, Name: "finance"},
	}
	if err := db.Create(&legacy).Error; err != nil {
		t.Fatalf("failed to insert legacy roles: %v", err)
	}

	if err := SeedRoles(db); err != nil {
		t.Fatalf("SeedRoles on legacy DB returned error: %v", err)
	}

	var r Role
	if err := db.First(&r, 1).Error; err != nil || r.Name != "super_admin" {
		t.Fatalf("legacy role 1 changed: %+v %v", r, err)
	}
	for id, name := range map[uint32]string{RoleFrontDesk: "Front Desk", RoleBackOffice: "Back Office"} {
		var got Role
		if err := db.First(&got, id).Error; err != nil || got.Name != name {
			t.Fatalf("role %d: got %+v %v, want %q", id, got, err, name)
		}
	}
}

func TestSeedRolesRejectsTakenStaffRoleID(t *testing.T) {
	dsn := fmt.Sprintf("file:testdb_role_taken_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite in-memory DB: %v", err)
	}
	if err := db.AutoMigrate(&Role{}); err != nil {
		t.Fatalf("failed to auto migrate: %v", err)
	}
	if err := db.Create(&Role{Model: gorm.Model{ID: uint(RoleFrontDesk)}, Name: "something_else"}).Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := SeedRoles(db); err == nil {
		t.Fatalf("expected error when staff role ID is taken by another role")
	}
}
