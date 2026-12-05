package endpoint_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/ariebrainware/basis-data-ltt/model"
)

func patchUserRole(t *testing.T, r http.Handler, token string, userID uint, roleID uint32) int {
	t.Helper()
	b, _ := json.Marshal(map[string]uint32{"role_id": roleID})
	rr, err := doRequest(r, requestParams{method: "PATCH", path: "/user/" + strconv.Itoa(int(userID)) + "/role", body: b, headers: map[string]string{"session-token": token}})
	if err != nil {
		t.Fatalf("patch role failed: %v", err)
	}
	return rr.Code
}

func TestAdminAssignsFrontDeskRole(t *testing.T) {
	r, db, adminToken := SetupServerWithAdmin(t)
	targetToken, targetID := CreateAndLoginUser(t, r, SignupCreds{Name: "Front Desk", Email: "frontdesk@example.com", Password: "frontdeskpass"})

	if code := patchUserRole(t, r, adminToken, targetID, model.RoleFrontDesk); code != http.StatusOK {
		t.Fatalf("expected 200, got %d", code)
	}

	var u model.User
	if err := db.First(&u, targetID).Error; err != nil {
		t.Fatalf("query user: %v", err)
	}
	if u.RoleID != model.RoleFrontDesk {
		t.Fatalf("role not updated: got %d", u.RoleID)
	}

	// The target's old session is revoked so it can't keep admin rights.
	rr, err := doRequest(r, requestParams{method: "GET", path: "/user", headers: map[string]string{"session-token": targetToken}})
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if rr.Code == http.StatusOK {
		t.Fatalf("old session still has admin access after role change")
	}
}

func TestUpdateUserRoleRejectsUnknownRole(t *testing.T) {
	r, _, adminToken := SetupServerWithAdmin(t)
	_, targetID := CreateAndLoginUser(t, r, SignupCreds{Name: "Target", Email: "target-role@example.com", Password: "targetpass"})

	if code := patchUserRole(t, r, adminToken, targetID, 99); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown role, got %d", code)
	}
}

func TestUpdateUserRoleNonAdminForbidden(t *testing.T) {
	r, db, adminToken := SetupServerWithAdmin(t)
	_, staffID := CreateAndLoginUser(t, r, SignupCreds{Name: "Staff", Email: "staff@example.com", Password: "staffpass"})
	if code := patchUserRole(t, r, adminToken, staffID, model.RoleBackOffice); code != http.StatusOK {
		t.Fatalf("setup: expected 200, got %d", code)
	}
	// Log in again to get a Back Office session.
	staffToken, _ := CreateAndLoginUserExisting(t, r, "staff@example.com", "staffpass")

	if code := patchUserRole(t, r, staffToken, staffID, model.RoleAdmin); code == http.StatusOK {
		t.Fatalf("back office user escalated to admin")
	}
	var u model.User
	if err := db.First(&u, staffID).Error; err != nil {
		t.Fatalf("query user: %v", err)
	}
	if u.RoleID != model.RoleBackOffice {
		t.Fatalf("role changed by non-admin: got %d", u.RoleID)
	}
}

func TestAdminCannotDemoteSelf(t *testing.T) {
	r, db, adminToken := SetupServerWithAdmin(t)
	var admin model.User
	if err := db.Where("email = ?", "admin@example.com").First(&admin).Error; err != nil {
		t.Fatalf("query admin: %v", err)
	}
	if code := patchUserRole(t, r, adminToken, admin.ID, model.RoleFrontDesk); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for self demotion, got %d", code)
	}
}

// CreateAndLoginUserExisting logs in an existing user and returns the session token and user id.
func CreateAndLoginUserExisting(t *testing.T, r http.Handler, email, password string) (string, uint) {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"email": email, "password": password})
	rr, err := doRequest(r, requestParams{method: "POST", path: "/login", body: b})
	if err != nil || rr.Code != http.StatusOK {
		t.Fatalf("login %s failed: %v %d %s", email, err, rr.Code, rr.Body.String())
	}
	var resp apiResp
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode login resp: %v", err)
	}
	var data struct {
		Token  string `json:"token"`
		UserID uint   `json:"user_id"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatalf("parse login data: %v", err)
	}
	return data.Token, data.UserID
}
