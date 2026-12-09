package middleware

import (
	"net/url"
	"strings"
	"testing"
)

func TestRedactedQueryMasksTokens(t *testing.T) {
	q, _ := url.ParseQuery("token=abc&session_token=def&Session-Token=ghi&limit=10")
	got := redactedQuery(q)
	for _, secret := range []string{"abc", "def", "ghi"} {
		if strings.Contains(got, secret) {
			t.Fatalf("secret %q leaked in %q", secret, got)
		}
	}
	if !strings.Contains(got, "limit=10") {
		t.Fatalf("non-sensitive params dropped: %q", got)
	}
}
