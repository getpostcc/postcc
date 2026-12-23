package auth

import "testing"

func TestValidateNewPasswordPolicy(t *testing.T) {
	for _, test := range []struct {
		password string
		valid    bool
	}{
		{"Abcde123", true},
		{"ABC123!@", true},
		{"abc123!@", true},
		{"ABCabc!@", true},
		{"Abcd12!", false},
		{"abcdefgh", false},
		{"AbcdEfgh", false},
		{"Abcdefg ", false},
		{"Abcdefg\u4e2d", false},
		{"Abcdefg1", true},
	} {
		if got := ValidateNewPassword(test.password) == nil; got != test.valid {
			t.Errorf("ValidateNewPassword(%q) valid=%v; want %v", test.password, got, test.valid)
		}
	}
}
