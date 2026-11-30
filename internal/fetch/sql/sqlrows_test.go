package sql

import (
	"reflect"
	"testing"
	"time"
)

// A time of day is the seconds since midnight, with the fraction, as its
// clock reads where it was written, in each form a driver gives it: a
// time.Time of the year 1 (sqlserver's time, snowflake's TIME) or the year 0
// in the session's zone (vertica's TIME and TIMETZ), text (postgres's TIME
// and TIMETZ, mysql's TIME, negative or past 24 hours too) and a
// time.Duration (clickhouse's Time and Time64). A date and a timestamp
// stay Unix times, and text of a TIME column that is no time stays text.
func TestASQLTimeOfDayIsItsSecondsSinceMidnight(t *testing.T) {
	plus2 := time.FixedZone("", 2*3600)
	for _, tc := range []struct {
		value  any
		dbType string
		want   any
	}{
		{time.Date(1, 1, 1, 13, 45, 30, 500_000_000, time.UTC), "TIME", 49530.5},
		{time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC), "TIME", 0.0},
		{time.Date(0, 1, 1, 23, 59, 59, 0, plus2), "TIME", 86399.0},
		{time.Date(0, 1, 1, 1, 0, 0, 0, plus2), "TIMETZ", 3600.0},
		{"13:45:30.25", "TIME", 49530.25},
		{"13:45:30+02", "TIMETZ", 49530.0},
		{"08:00:00-05:30", "TIMETZ", 28800.0},
		// pgx names timetz by its OID, having no name for it.
		{"13:45:30+02", sqlColumnType("1266"), 49530.0},
		{"13:45:30.5-05:30", sqlColumnType("1266"), 49530.5},
		{"$12.34", sqlColumnType("790"), "$12.34"},
		{"7", sqlColumnType("23"), "7"},
		{[]byte("838:59:59"), "TIME", 3020399.0},
		{[]byte("-01:00:00"), "TIME", -3600.0},
		{"12:30", "TIME", 45000.0},
		{90*time.Minute + 500*time.Millisecond, "Time", 5400.5},
		{90 * time.Minute, "Nullable(Time64(3))", 5400.0},
		{"later", "TIME", "later"},
		{"25:61:00", "TIME", "25:61:00"},
		{time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC), "DATE", 1704153600.0},
		{time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC), "DATETIME", 1704164645.0},
		{time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC), "TIMESTAMP", 1704164645.0},
		{"13:45:30", "VARCHAR", "13:45:30"},
	} {
		value, present, _, err := sqlValue(tc.value, tc.dbType)
		if err != nil || !present || !reflect.DeepEqual(value, tc.want) {
			t.Errorf("%#v %s: %#v %v %v, want %#v", tc.value, tc.dbType, value, present, err, tc.want)
		}
	}
}
