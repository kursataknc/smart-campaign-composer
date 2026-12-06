package campaign

import (
	"errors"
	"testing"
	"time"
)

func TestValidateSendAt_Bounds(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	plus3 := time.FixedZone("UTC+3", 3*3600)
	tests := []struct {
		name string
		at   time.Time
		err  error
	}{
		{"exactly the past tolerance", now.Add(-PastTolerance), nil},
		{"one microsecond past the tolerance", now.Add(-PastTolerance - time.Microsecond), ErrSendAtPast},
		{"sub-microsecond excess is rounded away, as Postgres does", now.Add(-PastTolerance - 500*time.Nanosecond), nil},
		{"now", now, nil},
		{"exactly the horizon", now.Add(MaxScheduleHorizon), nil},
		{"one microsecond past the horizon", now.Add(MaxScheduleHorizon + time.Microsecond), ErrSendAtTooFar},
		{"far past", now.Add(-48 * time.Hour), ErrSendAtPast},
		{"far future", now.Add(400 * 24 * time.Hour), ErrSendAtTooFar},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateSendAt(now, tc.at)
			if !errors.Is(err, tc.err) || (tc.err == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			if err == nil && got.Location() != time.UTC {
				t.Errorf("result zone = %v, want UTC", got.Location())
			}
		})
	}
	t.Run("an offset input is the same instant in UTC", func(t *testing.T) {
		in := time.Date(2026, 12, 14, 14, 30, 0, 0, plus3)
		got, err := ValidateSendAt(now, in)
		if err != nil || !got.Equal(in) || got.Location() != time.UTC || got.Hour() != 11 {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("the result is rounded to microseconds", func(t *testing.T) {
		in := now.Add(time.Hour + 123*time.Nanosecond)
		got, err := ValidateSendAt(now, in)
		if err != nil || got.Nanosecond()%1000 != 0 {
			t.Fatalf("got %v, %v", got, err)
		}
	})
}
