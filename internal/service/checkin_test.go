package service

import (
	"context"
	"testing"
	"time"

	dtoRes "github.com/cunex-club/quickattend-backend/internal/dto/response"
	"github.com/cunex-club/quickattend-backend/internal/entity"
	"github.com/cunex-club/quickattend-backend/internal/repository"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"gorm.io/datatypes"
)

type fakeCheckinRepo struct {
	repository.EventRepository
	existingRowId *datatypes.UUID
	existingAt    *time.Time
	allowAccess   bool
}

func (f *fakeCheckinRepo) CheckEventParticipation(context.Context, datatypes.UUID, datatypes.UUID) (*datatypes.UUID, *time.Time, error) {
	return f.existingRowId, f.existingAt, nil
}

func (f *fakeCheckinRepo) CheckEventAccess(context.Context, *uint8, uint64, string, datatypes.UUID) (bool, error) {
	return f.allowAccess, nil
}

func newCheckinTestService(repo *fakeCheckinRepo) *service {
	logger := zerolog.Nop()
	return &service{repo: repository.AllRepo{Event: repo}, logger: &logger}
}

func TestCheckCheckinStatusDuplicateKeepsOriginalTime(t *testing.T) {
	rowId := datatypes.UUID(uuid.New())
	firstScan := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	svc := newCheckinTestService(&fakeCheckinRepo{existingRowId: &rowId, existingAt: &firstScan})

	start := time.Now().Add(-time.Hour)
	end := time.Now().Add(time.Hour)
	status, checkinTime, gotRowId, apiErr := svc.CheckCheckinStatus(context.Background(),
		datatypes.UUID(uuid.New()), 7000000001, datatypes.UUID(uuid.New()), string(entity.AttendanceAll), nil, start, end)

	if apiErr != nil {
		t.Fatalf("unexpected error: %+v", apiErr)
	}
	if status != string(dtoRes.DUPLICATE) {
		t.Fatalf("status = %q, want %q", status, dtoRes.DUPLICATE)
	}
	if checkinTime == nil || !checkinTime.Equal(firstScan) {
		t.Fatalf("checkinTime = %v, want the first scan time %v", checkinTime, firstScan)
	}
	if gotRowId == nil || *gotRowId != rowId {
		t.Fatalf("rowId = %v, want %v", gotRowId, rowId)
	}
}

func TestCheckCheckinStatusOutsideEventTime(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name           string
		attendanceType entity.AttendanceType
		allowAccess    bool
		start, end     time.Time
		wantCode       string
		wantStatus     string
	}{
		{name: "not started yet", attendanceType: entity.AttendanceAll, start: now.Add(time.Hour), end: now.Add(2 * time.Hour), wantCode: ErrCodeEventNotActive},
		{name: "already ended", attendanceType: entity.AttendanceAll, start: now.Add(-2 * time.Hour), end: now.Add(-time.Hour), wantCode: ErrCodeEventNotActive},
		{name: "ended but participant not on whitelist reports no permission", attendanceType: entity.AttendanceWhitelist, allowAccess: false, start: now.Add(-2 * time.Hour), end: now.Add(-time.Hour), wantStatus: string(dtoRes.FAIL)},
		{name: "ended but whitelisted participant reports not active", attendanceType: entity.AttendanceWhitelist, allowAccess: true, start: now.Add(-2 * time.Hour), end: now.Add(-time.Hour), wantCode: ErrCodeEventNotActive},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newCheckinTestService(&fakeCheckinRepo{allowAccess: tt.allowAccess})
			status, _, _, apiErr := svc.CheckCheckinStatus(context.Background(),
				datatypes.UUID(uuid.New()), 7000000001, datatypes.UUID(uuid.New()), string(tt.attendanceType), nil, tt.start, tt.end)

			if tt.wantCode != "" {
				if apiErr == nil || apiErr.Code != tt.wantCode || apiErr.Status != 403 {
					t.Fatalf("got status %q, error %+v; want 403 %s", status, apiErr, tt.wantCode)
				}
				return
			}
			if apiErr != nil || status != tt.wantStatus {
				t.Fatalf("got status %q, error %+v; want status %q", status, apiErr, tt.wantStatus)
			}
		})
	}
}

func TestCheckCheckinStatusNewParticipantUsesNow(t *testing.T) {
	svc := newCheckinTestService(&fakeCheckinRepo{})

	before := time.Now().UTC()
	status, checkinTime, gotRowId, apiErr := svc.CheckCheckinStatus(context.Background(),
		datatypes.UUID(uuid.New()), 7000000001, datatypes.UUID(uuid.New()), string(entity.AttendanceAll), nil,
		before.Add(-time.Hour), before.Add(time.Hour))

	if apiErr != nil {
		t.Fatalf("unexpected error: %+v", apiErr)
	}
	if status != string(dtoRes.SUCCESS) {
		t.Fatalf("status = %q, want %q", status, dtoRes.SUCCESS)
	}
	if checkinTime == nil || checkinTime.Before(before) {
		t.Fatalf("checkinTime = %v, want a time at or after %v", checkinTime, before)
	}
	if gotRowId != nil {
		t.Fatalf("rowId = %v, want nil for a new check-in", gotRowId)
	}
}
