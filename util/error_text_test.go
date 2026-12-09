package util

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"testing"
)

func TestClientErrorTextHidesDatabaseErrors(t *testing.T) {
	hidden := []error{
		errors.New("Error 1062 (23000): Duplicate entry 'a@b.c' for key 'users.email'"),
		errors.New("dial tcp 10.0.0.5:3306: connect: connection refused"),
		fmt.Errorf("query failed: %w", driver.ErrBadConn),
		errors.New("UNIQUE constraint failed: users.email"),
	}
	for _, err := range hidden {
		if got := clientErrorText(err); got != genericDatabaseError {
			t.Errorf("clientErrorText(%q) = %q, want generic", err, got)
		}
	}
	for _, msg := range []string{"record not found", "invalid filename", "rate limit exceeded"} {
		if got := clientErrorText(errors.New(msg)); got != msg {
			t.Errorf("clientErrorText(%q) = %q, want unchanged", msg, got)
		}
	}
}
