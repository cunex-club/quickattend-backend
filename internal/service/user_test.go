package service

import "testing"

func TestIsOwnProfile(t *testing.T) {
	t.Parallel()

	const me = "3f0c8a52-6a0e-4c3b-9d5f-1b2a7c4e9d10"
	const other = "9b1d2e3f-4a5b-4c6d-8e7f-0a1b2c3d4e5f"
	cases := []struct {
		name     string
		callerID string
		targetID string
		want     bool
	}{
		{"own profile", me, me, true},
		{"other user", me, other, false},
		{"empty caller", "", me, false},
		{"both empty", "", "", false},
	}
	for _, tc := range cases {
		if got := isOwnProfile(tc.callerID, tc.targetID); got != tc.want {
			t.Errorf("isOwnProfile(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
