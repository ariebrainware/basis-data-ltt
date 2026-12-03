package endpoint_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/util"
)

func postCreateUser(t *testing.T, r http.Handler, token string, body map[string]interface{}) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	rr, err := doRequest(r, requestParams{method: "POST", path: "/user", body: b, headers: map[string]string{"session-token": token}})
	if err != nil {
		t.Fatalf("create user request failed: %v", err)
	}
	return rr
}

func TestAdminCreatesStaffAccounts(t *testing.T) {
	r, db, adminToken := SetupServerWithAdmin(t)

	cases := []struct {
		email  string
		roleID uint32
	}{
		{"wulan@example.com", model.RoleFrontDesk},
		{"marcella@example.com", model.RoleBackOffice},
		{"second-admin@example.com", model.RoleAdmin},
	}
	for _, tc := range cases {
		rr := postCreateUser(t, r, adminToken, map[string]interface{}{"name": "Staff", "email": tc.email, "role_id": tc.roleID, "password": "temporary123"})
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d %s", tc.email, rr.Code, rr.Body.String())
		}
		var u model.User
		if err := db.Where("email = ?", tc.email).First(&u).Error; err != nil {
			t.Fatalf("%s: user not stored: %v", tc.email, err)
		}
		if u.RoleID != tc.roleID {
			t.Fatalf("%s: got role %d, want %d", tc.email, u.RoleID, tc.roleID)
		}
		if ok, err := util.VerifyPassword("temporary123", u.Password, u.PasswordSalt); err != nil || !ok {
			t.Fatalf("%s: password not stored correctly: %v", tc.email, err)
		}
	}
}

func TestCreateUserWithoutPasswordUsesDefault(t *testing.T) {
	r, _, adminToken := SetupServerWithAdmin(t)

	rr := postCreateUser(t, r, adminToken, map[string]interface{}{"name": "Wulan", "email": "wulan-default@example.com", "role_id": model.RoleFrontDesk})
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d %s", rr.Code, rr.Body.String())
	}

	// Logging in with the default password must require a password change.
	b, _ := json.Marshal(map[string]string{"email": "wulan-default@example.com", "password": "LTT2025"})
	login, err := doRequest(r, requestParams{method: "POST", path: "/login", body: b})
	if err != nil || login.Code != http.StatusOK {
		t.Fatalf("login with default password failed: %v %d %s", err, login.Code, login.Body.String())
	}
	var resp apiResp
	if err := json.Unmarshal(login.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	var data struct {
		MustChangePassword bool `json:"must_change_password"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatalf("parse login data: %v", err)
	}
	if !data.MustChangePassword {
		t.Fatalf("expected must_change_password for default password")
	}
}

func TestCreateUserValidation(t *testing.T) {
	r, _, adminToken := SetupServerWithAdmin(t)

	bad := []map[string]interface{}{
		{"name": "T", "email": "therapist@example.com", "role_id": model.RoleTherapist},
		{"name": "U", "email": "unknown@example.com", "role_id": 99},
		{"name": "S", "email": "short@example.com", "role_id": model.RoleFrontDesk, "password": "short"},
		{"name": " ", "email": "blank@example.com", "role_id": model.RoleFrontDesk},
		{"name": "Dup", "email": "admin@example.com", "role_id": model.RoleFrontDesk},
	}
	for _, body := range bad {
		if rr := postCreateUser(t, r, adminToken, body); rr.Code != http.StatusBadRequest {
			t.Fatalf("%v: expected 400, got %d %s", body, rr.Code, rr.Body.String())
		}
	}
}

func TestOnlyAdminCanCreateUsers(t *testing.T) {
	r, db, adminToken := SetupServerWithAdmin(t)
	if rr := postCreateUser(t, r, adminToken, map[string]interface{}{"name": "Front", "email": "front@example.com", "role_id": model.RoleFrontDesk, "password": "frontpass1"}); rr.Code != http.StatusOK {
		t.Fatalf("setup: %d %s", rr.Code, rr.Body.String())
	}
	frontToken, _ := CreateAndLoginUserExisting(t, r, "front@example.com", "frontpass1")

	rr := postCreateUser(t, r, frontToken, map[string]interface{}{"name": "Sneaky", "email": "sneaky@example.com", "role_id": model.RoleAdmin, "password": "sneakypass"})
	if rr.Code == http.StatusOK {
		t.Fatalf("front desk was able to create a user")
	}
	var count int64
	db.Model(&model.User{}).Where("email = ?", "sneaky@example.com").Count(&count)
	if count != 0 {
		t.Fatalf("user created by non-admin")
	}
}
