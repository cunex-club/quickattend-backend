package service

import (
	"strings"
	"testing"

	dtoReq "github.com/cunex-club/quickattend-backend/internal/dto/request"
	"github.com/cunex-club/quickattend-backend/internal/entity"
)

func TestValidateCoordinates(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		lat     float64
		long    float64
		wantErr bool
	}{
		{"chula", 13.7384, 100.5321, false},
		{"zero", 0, 0, false},
		{"edges", -90, 180, false},
		{"other edges", 90, -180, false},
		{"lat too high", 91, 100, true},
		{"lat too low", -90.1, 100, true},
		{"long too high", 13, 181, true},
		{"long too low", 13, -180.5, true},
	}
	for _, tc := range cases {
		if err := validateCoordinates(tc.lat, tc.long); (err != nil) != tc.wantErr {
			t.Errorf("validateCoordinates(%s) error = %v, wantErr %v", tc.name, err, tc.wantErr)
		}
	}
}

func TestValidateEvaluationForm(t *testing.T) {
	t.Parallel()

	cases := []struct {
		link    string
		wantErr bool
	}{
		{"", false},
		{"   ", false},
		{"https://forms.gle/abc123", false},
		{"http://example.com/form", false},
		{" https://example.com/form ", false},
		{"javascript:alert(1)", true},
		{"JavaScript:alert(1)", true},
		{"data:text/html,<script>alert(1)</script>", true},
		{"ftp://example.com/form", true},
		{"https://", true},
		{"forms.gle/abc123", true},
		{"not a url", true},
	}
	for _, tc := range cases {
		if err := validateEvaluationForm(tc.link); (err != nil) != tc.wantErr {
			t.Errorf("validateEvaluationForm(%q) error = %v, wantErr %v", tc.link, err, tc.wantErr)
		}
	}
}

func TestValidateFacultyNo(t *testing.T) {
	t.Parallel()

	for _, no := range []uint64{21, 30, 40} {
		if err := validateFacultyNo(no); err != nil {
			t.Errorf("validateFacultyNo(%d) = %v, want nil", no, err)
		}
	}
	for _, no := range []uint64{0, 1, 20, 41, 99, 255, 256} {
		if err := validateFacultyNo(no); err == nil {
			t.Errorf("validateFacultyNo(%d) = nil, want error", no)
		}
	}
}

func TestIsValidPersonRefID(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		refID uint64
		want  bool
	}{
		{"staff 8 digits", 12345678, true},
		{"staff with leading zeros", 123456, true},
		{"smallest staff id", 1, true},
		{"largest staff id", 99_999_999, true},
		{"student 10 digits", 6600000001, true},
		{"smallest student id", 1_000_000_000, true},
		{"largest student id", 9_999_999_999, true},
		{"zero", 0, false},
		{"9 digits", 660000001, false},
		{"11 digits", 66000000011, false},
	}
	for _, tc := range cases {
		if got := isValidPersonRefID(tc.refID); got != tc.want {
			t.Errorf("isValidPersonRefID(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAnyToUint64(t *testing.T) {
	t.Parallel()

	valid := []struct {
		in   any
		want uint64
	}{
		{float64(6600000001), 6600000001},
		{"6600000001", 6600000001},
		{" 00123456 ", 123456},
		{int(21), 21},
		{int64(21), 21},
		{uint64(21), 21},
	}
	for _, tc := range valid {
		got, err := anyToUint64(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("anyToUint64(%#v) = %d, %v; want %d, nil", tc.in, got, err, tc.want)
		}
	}

	for _, in := range []any{"abc", "", "-1", "1.5", float64(-1), float64(1.5), float64(1e20), int(-1), true, nil} {
		_, err := anyToUint64(in)
		if err == nil {
			t.Errorf("anyToUint64(%#v) = nil error, want error", in)
			continue
		}
		if strings.Contains(err.Error(), "strconv") {
			t.Errorf("anyToUint64(%#v) leaks parser error: %v", in, err)
		}
	}
}

func TestBuildAttendanceTargetsValidatesValues(t *testing.T) {
	t.Parallel()

	whitelist, _, err := buildAttendanceTargets(entity.AttendanceWhitelist, []any{"6600000001", "00123456", float64(12345678)})
	if err != nil || len(whitelist) != 3 {
		t.Fatalf("valid whitelist: got %d rows, err %v", len(whitelist), err)
	}

	_, faculties, err := buildAttendanceTargets(entity.AttendanceFaculties, []any{"21", float64(40)})
	if err != nil || len(faculties) != 2 || faculties[0].FacultyNO != 21 || faculties[1].FacultyNO != 40 {
		t.Fatalf("valid faculties: got %#v, err %v", faculties, err)
	}

	rejects := []struct {
		name     string
		at       entity.AttendanceType
		attendee []any
		wantMsg  string
	}{
		{"9-digit ref_id", entity.AttendanceWhitelist, []any{"6600000001", "660000001"}, "attendee[1] must be an 8-digit staff ID or a 10-digit student ID"},
		{"text ref_id", entity.AttendanceWhitelist, []any{"abc"}, "attendee[0] must be a whole number"},
		{"faculty 99", entity.AttendanceFaculties, []any{"99"}, "attendee[0] must be a faculty code between 21 and 40"},
		{"faculty 300", entity.AttendanceFaculties, []any{"21", float64(300)}, "attendee[1] must be a faculty code between 21 and 40"},
		{"faculty text", entity.AttendanceFaculties, []any{"eng"}, "attendee[0] must be a whole number"},
	}
	for _, tc := range rejects {
		_, _, err := buildAttendanceTargets(tc.at, tc.attendee)
		if err == nil || err.Error() != tc.wantMsg {
			t.Errorf("%s: error = %v, want %q", tc.name, err, tc.wantMsg)
		}
	}
}

func TestBuildEventUsersInputValidatesRefID(t *testing.T) {
	t.Parallel()

	ok := []dtoReq.ManagerStaffReq{
		{RefID: 123, Role: string(entity.OWNER)},
		{RefID: 12345678, Role: string(entity.MANAGER)},
		{RefID: 6600000001, Role: string(entity.STAFF)},
	}
	if _, err := buildEventUsersInput(ok); err != nil {
		t.Fatalf("valid managers_and_staff: %v", err)
	}

	bad := []dtoReq.ManagerStaffReq{
		{RefID: 12345678, Role: string(entity.OWNER)},
		{RefID: 660000001, Role: string(entity.STAFF)},
	}
	_, err := buildEventUsersInput(bad)
	want := "managers_and_staff[1].ref_id must be an 8-digit staff ID or a 10-digit student ID"
	if err == nil || err.Error() != want {
		t.Fatalf("9-digit staff ref_id: error = %v, want %q", err, want)
	}
}
