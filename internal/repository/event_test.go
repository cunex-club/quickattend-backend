package repository

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

type sqlRecorder struct {
	gormlogger.Interface
	sql []string
}

func (r *sqlRecorder) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()
	r.sql = append(r.sql, sql)
}

func newDryRunRepository(t *testing.T) (*repository, *sqlRecorder) {
	t.Helper()
	rec := &sqlRecorder{Interface: gormlogger.Discard}
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: "host=127.0.0.1 port=1 user=none dbname=none sslmode=disable"}), &gorm.Config{
		DryRun:               true,
		DisableAutomaticPing: true,
		Logger:               rec,
	})
	if err != nil {
		t.Fatalf("open dry-run db: %v", err)
	}
	return &repository{db: db}, rec
}

func TestGetMyEventsOrdersByStartTime(t *testing.T) {
	cases := []struct {
		name   string
		search string
	}{
		{name: "without search", search: ""},
		{name: "with search", search: "workshop"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, rec := newDryRunRepository(t)

			_, err := repo.GetMyEvents(&GetEventsArguments{
				UserID: datatypes.UUID(uuid.New()),
				Search: tc.search,
				Ctx:    context.Background(),
			})
			if !errors.Is(err, gorm.ErrDryRunModeUnsupported) {
				t.Fatalf("expected dry-run error, got %v", err)
			}
			if len(rec.sql) != 1 {
				t.Fatalf("expected 1 query, got %d: %q", len(rec.sql), rec.sql)
			}

			sql := rec.sql[0]
			if !strings.HasSuffix(strings.TrimSpace(sql), "ORDER BY e.start_time, e.id") {
				t.Fatalf("expected query to end with ORDER BY e.start_time, e.id, got %q", sql)
			}
			if strings.Contains(sql, "LIMIT") || strings.Contains(sql, "OFFSET") {
				t.Fatalf("expected the full list without paging, got %q", sql)
			}
		})
	}
}
