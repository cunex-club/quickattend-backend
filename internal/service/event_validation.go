package service

import (
	"fmt"
	"net/url"
	"strings"
)

const (
	minFacultyNo uint64 = 21
	maxFacultyNo uint64 = 40

	maxStaffRefID   uint64 = 99_999_999
	minStudentRefID uint64 = 1_000_000_000
	maxStudentRefID uint64 = 9_999_999_999
)

func validateCoordinates(lat float64, long float64) error {
	if lat < -90 || lat > 90 {
		return fmt.Errorf("location_lat must be between -90 and 90")
	}
	if long < -180 || long > 180 {
		return fmt.Errorf("location_long must be between -180 and 180")
	}
	return nil
}

func validateEvaluationForm(link string) error {
	trimmed := strings.TrimSpace(link)
	if trimmed == "" {
		return nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("evaluation_form must be an http or https URL")
	}
	return nil
}

func validateFacultyNo(no uint64) error {
	if no < minFacultyNo || no > maxFacultyNo {
		return fmt.Errorf("must be a faculty code between %d and %d", minFacultyNo, maxFacultyNo)
	}
	return nil
}

func isValidPersonRefID(refID uint64) bool {
	return (refID >= 1 && refID <= maxStaffRefID) ||
		(refID >= minStudentRefID && refID <= maxStudentRefID)
}
