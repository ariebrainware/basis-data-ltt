package endpoint_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/util"
)

func adminRequest(t *testing.T, r http.Handler, method, path, token string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	rr, err := doRequest(r, requestParams{method: method, path: path, body: b, headers: map[string]string{"session-token": token}})
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, path, err)
	}
	return rr
}

func loginCode(t *testing.T, r http.Handler, email, password string) int {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"email": email, "password": password})
	rr, err := doRequest(r, requestParams{method: "POST", path: "/login", body: b})
	if err != nil {
		t.Fatalf("login request failed: %v", err)
	}
	return rr.Code
}

// createStaff creates a Front Desk user via the admin API and returns its ID.
func createStaff(t *testing.T, r http.Handler, adminToken, email, password string) uint {
	t.Helper()
	rr := postCreateUser(t, r, adminToken, map[string]interface{}{"name": "Staff", "email": email, "role_id": model.RoleFrontDesk, "password": password})
	if rr.Code != http.StatusOK {
		t.Fatalf("create staff: %d %s", rr.Code, rr.Body.String())
	}
	var resp apiResp
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	var data struct {
		User struct {
			ID uint `json:"ID"`
		} `json:"user"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil || data.User.ID == 0 {
		t.Fatalf("parse created user id: %v %s", err, rr.Body.String())
	}
	return data.User.ID
}

func userPath(id uint, suffix string) string {
	return "/user/" + strconv.Itoa(int(id)) + suffix
}

func TestDeactivateAndReactivateUser(t *testing.T) {
	r, db, adminToken := SetupServerWithAdmin(t)
	id := createStaff(t, r, adminToken, "wulan@example.com", "wulanpass1")
	staffToken, _ := CreateAndLoginUserExisting(t, r, "wulan@example.com", "wulanpass1")

	if rr := adminRequest(t, r, "PATCH", userPath(id, "/status"), adminToken, map[string]bool{"active": false}); rr.Code != http.StatusOK {
		t.Fatalf("deactivate: %d %s", rr.Code, rr.Body.String())
	}
	var u model.User
	db.First(&u, id)
	if u.DeactivatedAt == nil {
		t.Fatalf("deactivated_at not set")
	}

	// Existing session is revoked and login is refused.
	if rr := adminRequest(t, r, "DELETE", "/logout", staffToken, nil); rr.Code == http.StatusOK {
		t.Fatalf("deactivated user's session still valid")
	}
	if code := loginCode(t, r, "wulan@example.com", "wulanpass1"); code != http.StatusForbidden {
		t.Fatalf("expected 403 for deactivated login, got %d", code)
	}

	if rr := adminRequest(t, r, "PATCH", userPath(id, "/status"), adminToken, map[string]bool{"active": true}); rr.Code != http.StatusOK {
		t.Fatalf("activate: %d %s", rr.Code, rr.Body.String())
	}
	if code := loginCode(t, r, "wulan@example.com", "wulanpass1"); code != http.StatusOK {
		t.Fatalf("expected login after reactivation, got %d", code)
	}
}

func TestUserStatusRequiresActiveField(t *testing.T) {
	r, _, adminToken := SetupServerWithAdmin(t)
	id := createStaff(t, r, adminToken, "field@example.com", "fieldpass1")
	if rr := adminRequest(t, r, "PATCH", userPath(id, "/status"), adminToken, map[string]string{}); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 without active, got %d", rr.Code)
	}
}

func TestResetPasswordToDefault(t *testing.T) {
	r, _, adminToken := SetupServerWithAdmin(t)
	id := createStaff(t, r, adminToken, "marcella@example.com", "marcellapass")
	staffToken, _ := CreateAndLoginUserExisting(t, r, "marcella@example.com", "marcellapass")

	rr := adminRequest(t, r, "POST", userPath(id, "/reset-password"), adminToken, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rr.Code, rr.Body.String())
	}
	if rr := adminRequest(t, r, "DELETE", "/logout", staffToken, nil); rr.Code == http.StatusOK {
		t.Fatalf("session still valid after password reset")
	}
	if code := loginCode(t, r, "marcella@example.com", "marcellapass"); code == http.StatusOK {
		t.Fatalf("old password still works")
	}

	b, _ := json.Marshal(map[string]string{"email": "marcella@example.com", "password": "LTT2025"})
	login, _ := doRequest(r, requestParams{method: "POST", path: "/login", body: b})
	if login.Code != http.StatusOK {
		t.Fatalf("login with default password: %d %s", login.Code, login.Body.String())
	}
	var resp apiResp
	_ = json.Unmarshal(login.Body.Bytes(), &resp)
	var data struct {
		MustChangePassword bool `json:"must_change_password"`
	}
	_ = json.Unmarshal(resp.Data, &data)
	if !data.MustChangePassword {
		t.Fatalf("expected must_change_password after reset to default")
	}
}

func TestResetPasswordCustomAndUnlocks(t *testing.T) {
	r, db, adminToken := SetupServerWithAdmin(t)
	id := createStaff(t, r, adminToken, "locked@example.com", "lockedpass1")

	until := time.Now().Add(time.Hour).Unix()
	db.Model(&model.User{}).Where("id = ?", id).Updates(map[string]interface{}{"failed_attempts": 5, "locked_until": until})

	if rr := adminRequest(t, r, "POST", userPath(id, "/reset-password"), adminToken, map[string]string{"password": "short"}); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for short password, got %d", rr.Code)
	}
	if rr := adminRequest(t, r, "POST", userPath(id, "/reset-password"), adminToken, map[string]string{"password": "brandnewpass"}); rr.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rr.Code, rr.Body.String())
	}

	var u model.User
	db.First(&u, id)
	if u.LockedUntil != nil || u.FailedAttempts != 0 {
		t.Fatalf("account not unlocked: locked_until=%v failed=%d", u.LockedUntil, u.FailedAttempts)
	}
	if ok, err := util.VerifyPassword("brandnewpass", u.Password, u.PasswordSalt); err != nil || !ok {
		t.Fatalf("new password not stored: %v", err)
	}
	if code := loginCode(t, r, "locked@example.com", "brandnewpass"); code != http.StatusOK {
		t.Fatalf("login with new password: %d", code)
	}
}

func TestAdminCannotDeactivateOrResetSelf(t *testing.T) {
	r, db, adminToken := SetupServerWithAdmin(t)
	var admin model.User
	db.Where("email = ?", "admin@example.com").First(&admin)

	if rr := adminRequest(t, r, "PATCH", userPath(admin.ID, "/status"), adminToken, map[string]bool{"active": false}); rr.Code != http.StatusBadRequest {
		t.Fatalf("self deactivate: expected 400, got %d", rr.Code)
	}
	if rr := adminRequest(t, r, "POST", userPath(admin.ID, "/reset-password"), adminToken, nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("self reset: expected 400, got %d", rr.Code)
	}
}

func TestNonAdminCannotDeactivateOrReset(t *testing.T) {
	r, db, adminToken := SetupServerWithAdmin(t)
	createStaff(t, r, adminToken, "front@example.com", "frontpass1")
	otherID := createStaff(t, r, adminToken, "other@example.com", "otherpass1")
	frontToken, _ := CreateAndLoginUserExisting(t, r, "front@example.com", "frontpass1")

	if rr := adminRequest(t, r, "PATCH", userPath(otherID, "/status"), frontToken, map[string]bool{"active": false}); rr.Code == http.StatusOK {
		t.Fatalf("front desk deactivated a user")
	}
	if rr := adminRequest(t, r, "POST", userPath(otherID, "/reset-password"), frontToken, map[string]string{"password": "hijacked123"}); rr.Code == http.StatusOK {
		t.Fatalf("front desk reset a password")
	}
	var u model.User
	db.First(&u, otherID)
	if u.DeactivatedAt != nil {
		t.Fatalf("user deactivated by non-admin")
	}
	if ok, _ := util.VerifyPassword("otherpass1", u.Password, u.PasswordSalt); !ok {
		t.Fatalf("password changed by non-admin")
	}
}

// Two logins by the same user within one second used to produce the same
// session token and the second failed with a unique-index error.
func TestRepeatedLoginGetsUniqueTokens(t *testing.T) {
	r, _, adminToken := SetupServerWithAdmin(t)
	createStaff(t, r, adminToken, "twice@example.com", "twicepass1")

	first, _ := CreateAndLoginUserExisting(t, r, "twice@example.com", "twicepass1")
	second, _ := CreateAndLoginUserExisting(t, r, "twice@example.com", "twicepass1")
	if first == second {
		t.Fatalf("expected distinct session tokens")
	}
}

// An account on the shared default password may only change it: the flag is
// persisted and the API refuses other requests until a new password is set.
func TestDefaultPasswordMustBeChangedBeforeUsingAPI(t *testing.T) {
	r, db, adminToken := SetupServerWithAdmin(t)
	rr := postCreateUser(t, r, adminToken, map[string]interface{}{"name": "Eddy", "email": "eddy@example.com", "role_id": model.RoleAdmin})
	if rr.Code != http.StatusOK {
		t.Fatalf("create with default password: %d %s", rr.Code, rr.Body.String())
	}
	var u model.User
	db.Where("email = ?", "eddy@example.com").First(&u)
	if !u.MustChangePassword {
		t.Fatalf("must_change_password not persisted")
	}

	token, _ := CreateAndLoginUserExisting(t, r, "eddy@example.com", "LTT2025")
	blocked := adminRequest(t, r, "GET", "/user", token, nil)
	if blocked.Code != http.StatusForbidden || !strings.Contains(blocked.Body.String(), "password change required") {
		t.Fatalf("expected 403 password change required, got %d %s", blocked.Code, blocked.Body.String())
	}

	if rr := adminRequest(t, r, "PATCH", "/user", token, map[string]string{"password": "eddynewpass"}); rr.Code != http.StatusOK {
		t.Fatalf("change password: %d %s", rr.Code, rr.Body.String())
	}
	db.First(&u, u.ID)
	if u.MustChangePassword {
		t.Fatalf("must_change_password still set after changing password")
	}

	newToken, _ := CreateAndLoginUserExisting(t, r, "eddy@example.com", "eddynewpass")
	if rr := adminRequest(t, r, "GET", "/user", newToken, nil); rr.Code != http.StatusOK {
		t.Fatalf("after change: %d %s", rr.Code, rr.Body.String())
	}
}

// Users who were given the default before the flag existed are caught at login.
func TestLoginWithDefaultPasswordSetsFlag(t *testing.T) {
	r, db, adminToken := SetupServerWithAdmin(t)
	id := createStaff(t, r, adminToken, "legacy@example.com", "LTT2025-not")
	salt, _ := util.GenerateSalt()
	hashed, _ := util.HashPasswordArgon2("LTT2025", salt)
	db.Model(&model.User{}).Where("id = ?", id).Updates(map[string]interface{}{"password": hashed, "password_salt": salt, "must_change_password": false})

	token, _ := CreateAndLoginUserExisting(t, r, "legacy@example.com", "LTT2025")
	var u model.User
	db.First(&u, id)
	if !u.MustChangePassword {
		t.Fatalf("login with default password did not set must_change_password")
	}
	if rr := adminRequest(t, r, "DELETE", "/logout", token, nil); rr.Code != http.StatusOK {
		t.Fatalf("logout should stay allowed: %d %s", rr.Code, rr.Body.String())
	}
}

func TestCreateUserRejectsShortExplicitPassword(t *testing.T) {
	r, _, adminToken := SetupServerWithAdmin(t)
	rr := postCreateUser(t, r, adminToken, map[string]interface{}{"name": "S", "email": "short@example.com", "role_id": model.RoleFrontDesk, "password": "short"})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for short password, got %d %s", rr.Code, rr.Body.String())
	}
}

func TestUpdateUserRoleReturnsNewRole(t *testing.T) {
	r, _, adminToken := SetupServerWithAdmin(t)
	id := createStaff(t, r, adminToken, "role@example.com", "rolepass1")
	rr := adminRequest(t, r, "PATCH", userPath(id, "/role"), adminToken, map[string]uint32{"role_id": model.RoleBackOffice})
	if rr.Code != http.StatusOK {
		t.Fatalf("update role: %d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), `"role_id":7`) {
		t.Fatalf("response should carry the new role: %s", rr.Body.String())
	}
}

// Therapist logins need a therapist row, so the role is refused without one.
func TestUpdateUserRoleRefusesTherapistWithoutRecord(t *testing.T) {
	r, db, adminToken := SetupServerWithAdmin(t)
	id := createStaff(t, r, adminToken, "nother@example.com", "notherpass")
	rr := adminRequest(t, r, "PATCH", userPath(id, "/role"), adminToken, map[string]uint32{"role_id": model.RoleTherapist})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d %s", rr.Code, rr.Body.String())
	}
	var u model.User
	db.First(&u, id)
	if u.RoleID != model.RoleFrontDesk {
		t.Fatalf("role changed to %d", u.RoleID)
	}

	db.Create(&model.Therapist{FullName: "Nother", Email: "nother@example.com"})
	if rr := adminRequest(t, r, "PATCH", userPath(id, "/role"), adminToken, map[string]uint32{"role_id": model.RoleTherapist}); rr.Code != http.StatusOK {
		t.Fatalf("with therapist record: %d %s", rr.Code, rr.Body.String())
	}
}
