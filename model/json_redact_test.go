package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPatientJSONOmitsPassword(t *testing.T) {
	p := Patient{FullName: "Jane", Password: "secret-hash"}
	for _, v := range []interface{}{p, &p, []Patient{p}} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "secret-hash") || strings.Contains(string(b), `"password"`) {
			t.Fatalf("password leaked: %s", b)
		}
		if !strings.Contains(string(b), `"full_name":"Jane"`) {
			t.Fatalf("other fields missing: %s", b)
		}
	}
}

func TestTherapistJSONOmitsPassword(t *testing.T) {
	th := Therapist{FullName: "Dr", Password: "secret-hash"}
	b, err := json.Marshal(&th)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "secret-hash") {
		t.Fatalf("password leaked: %s", b)
	}
	if !strings.Contains(string(b), `"ID":`) {
		t.Fatalf("embedded gorm.Model fields missing: %s", b)
	}
}
