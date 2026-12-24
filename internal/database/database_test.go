package database

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestGormLoggerSkipsRecordNotFound(t *testing.T) {
	var out bytes.Buffer
	l := newGormLogger(&out)

	l.Trace(context.Background(), time.Now(), func() (string, int64) {
		return `SELECT * FROM "users" WHERE ref_id = $1`, 0
	}, gorm.ErrRecordNotFound)

	if out.Len() != 0 {
		t.Fatalf("expected no log for record not found, got %q", out.String())
	}
}

func TestGormLoggerLogsRealErrorsWithoutColor(t *testing.T) {
	var out bytes.Buffer
	l := newGormLogger(&out)

	l.Trace(context.Background(), time.Now(), func() (string, int64) {
		return `INSERT INTO "users" VALUES ($1)`, -1
	}, errors.New("duplicate key value"))

	got := out.String()
	if !strings.Contains(got, "duplicate key value") || !strings.Contains(got, `INSERT INTO "users" VALUES ($1)`) {
		t.Fatalf("expected error and SQL in log, got %q", got)
	}
	if strings.Contains(got, "\x1b[") {
		t.Fatalf("expected no ANSI color codes, got %q", got)
	}
}

func TestGormLoggerLogsSlowQueries(t *testing.T) {
	var out bytes.Buffer
	l := newGormLogger(&out)

	l.Trace(context.Background(), time.Now().Add(-time.Second), func() (string, int64) {
		return `SELECT * FROM "events"`, 3
	}, nil)

	if !strings.Contains(out.String(), "SLOW SQL") {
		t.Fatalf("expected slow query log, got %q", out.String())
	}
}

func TestGormLoggerDropsQueryParams(t *testing.T) {
	filter, ok := newGormLogger(&bytes.Buffer{}).(gorm.ParamsFilter)
	if !ok {
		t.Fatal("expected logger to implement gorm.ParamsFilter")
	}

	sql, params := filter.ParamsFilter(context.Background(), `SELECT * FROM "users" WHERE ref_id = $1`, uint64(6600000001))

	if sql != `SELECT * FROM "users" WHERE ref_id = $1` || params != nil {
		t.Fatalf("expected SQL unchanged and params dropped, got %q %v", sql, params)
	}
}

func TestGormLoggerDropsQueryParamsInScanRecorder(t *testing.T) {
	newGormLogger(&bytes.Buffer{})
	var recorder any = gormlogger.Recorder.New()
	filter, ok := recorder.(gorm.ParamsFilter)
	if !ok {
		t.Fatal("expected the Scan recorder to implement gorm.ParamsFilter")
	}

	_, params := filter.ParamsFilter(context.Background(), `SELECT * FROM "users" WHERE ref_id = $1`, uint64(6600000001))

	if params != nil {
		t.Fatalf("expected the Scan recorder to drop params, got %v", params)
	}
}
