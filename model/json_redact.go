package model

import "encoding/json"

// MarshalJSON leaves the password hash out of every API response. The field
// still exists on the struct so it can be stored and compared server side.
func (p Patient) MarshalJSON() ([]byte, error) {
	type patientAlias Patient
	return json.Marshal(struct {
		patientAlias
		Password *string `json:"password,omitempty"`
	}{patientAlias: patientAlias(p)})
}

// MarshalJSON leaves the password hash out of every API response.
func (t Therapist) MarshalJSON() ([]byte, error) {
	type therapistAlias Therapist
	return json.Marshal(struct {
		therapistAlias
		Password *string `json:"password,omitempty"`
	}{therapistAlias: therapistAlias(t)})
}
