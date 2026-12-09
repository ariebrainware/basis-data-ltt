package endpoint_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ariebrainware/basis-data-ltt/endpoint"
	"github.com/ariebrainware/basis-data-ltt/middleware"
	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/util"
)

// loginRaw logs in without the test helpers, so the caller controls headers.
func loginRaw(t *testing.T, headers map[string]string) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	db := setupTestDB(t)
	r := setupTestRouter(db)

	salt, _ := util.GenerateSalt()
	hash, err := util.HashPasswordArgon2("a-strong-password", salt)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	if err := db.Create(&model.User{Name: "Delivery", Email: "delivery@example.com", Password: hash, PasswordSalt: salt, RoleID: 1}).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	body, _ := json.Marshal(map[string]string{"email": "delivery@example.com", "password": "a-strong-password"})
	req := httptest.NewRequest(http.MethodPost, "/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Data map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return rr, resp.Data
}

func hasSessionCookie(rr *httptest.ResponseRecorder) bool {
	for _, c := range rr.Result().Cookies() {
		if c.Name == middleware.SessionCookieName && c.Value != "" && c.HttpOnly {
			return true
		}
	}
	return false
}

func TestLogin_BrowserGetsCookieButNoBodyToken(t *testing.T) {
	rr, data := loginRaw(t, nil)
	if _, present := data["token"]; present {
		t.Fatalf("login response must not expose the token to page scripts: %v", data)
	}
	if !hasSessionCookie(rr) {
		t.Fatal("expected an HttpOnly session cookie")
	}
}

func TestLogin_APIClientCanOptInToBodyToken(t *testing.T) {
	rr, data := loginRaw(t, map[string]string{endpoint.TokenDeliveryHeader: "token"})
	if tok, _ := data["token"].(string); tok == "" {
		t.Fatalf("expected token in body when %s: token is sent: %v", endpoint.TokenDeliveryHeader, data)
	}
	if !hasSessionCookie(rr) {
		t.Fatal("expected an HttpOnly session cookie")
	}
}
