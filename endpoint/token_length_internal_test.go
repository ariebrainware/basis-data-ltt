package endpoint

import (
	"strings"
	"testing"

	"github.com/ariebrainware/basis-data-ltt/model"
)

// The sessions.session_token column is varchar(512); a token for the longest
// allowed email (100 chars) must still fit, or MySQL rejects the session
// insert and the login fails.
func TestLoginTokenFitsSessionColumn(t *testing.T) {
	email := strings.Repeat("a", 100-len("@example.com")) + "@example.com"
	token, err := createJWTToken(model.User{Email: email, RoleID: model.RoleAdmin})
	if err != nil {
		t.Fatalf("createJWTToken: %v", err)
	}
	if len(token) > 512 {
		t.Fatalf("token is %d chars, longer than the 512-char session_token column", len(token))
	}
}
