package api

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/cryptoutil"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestSummarySeparatesRetentionFromMissingBackups(t *testing.T) {
	first := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	removedAt := first.Add(time.Hour)
	now := first.AddDate(0, 0, 3).Add(12 * time.Hour)
	acc := newSummaryAcc(first)
	snapshot := &v1.ResticSnapshot{Id: "removed", UnixTimeMs: removedAt.UnixMilli()}
	acc.observeRetention(snapshot)
	acc.observeRetention(snapshot) // repeated records cannot double-count a snapshot
	acc.okBackupDates = append(acc.okBackupDates, now.Add(-time.Hour))

	history := acc.finalize("test", now, 30*time.Hour).HistoryLast_30Days
	if got := len(history); got != 4 {
		t.Fatalf("got %d days, want 4", got)
	}
	if got := history[0]; got.Overdue || got.GetRetentionRemoved() != 1 {
		t.Fatalf("retention day was not recorded correctly: %v", got)
	}
	if got := history[1]; !got.Overdue || got.GetRetentionRemoved() != 0 {
		t.Fatalf("a genuinely missed day must stay overdue: %v", got)
	}
	if got := history[3]; got.Overdue || got.GetRetentionRemoved() != 0 {
		t.Fatalf("a fresh backup must not inherit a retention marker: %v", got)
	}
}

func TestGetSummaryDashboardRoutesRetentionByPlan(t *testing.T) {
	repoGUID := cryptoutil.MustRandomID(cryptoutil.DefaultIDBits)
	sut := createSystemUnderTest(t, createConfigManager(&v1.Config{
		Version: 4, Modno: 1234, Instance: "test",
		Repos: []*v1.Repo{
			{Id: "local", Guid: repoGUID, Uri: t.TempDir(), Password: "test"},
		},
		Plans: []*v1.Plan{
			{Id: "a", Repo: "local", Paths: []string{t.TempDir()}},
			{Id: "b", Repo: "local", Paths: []string{t.TempDir()}},
		},
	}))
	now := time.Now()
	snapshotTime := localMidnight(now).AddDate(0, 0, -3).Add(time.Hour)
	for idx, policy := range []*v1.RetentionPolicy{
		{Policy: &v1.RetentionPolicy_PolicyKeepLastN{PolicyKeepLastN: 7}},
		nil, // a manual removal cannot produce a retention marker
	} {
		start := now.Add(-time.Duration(idx+1) * time.Hour).UnixMilli()
		snapshotID := []string{"a-retention", "a-manual"}[idx]
		if err := sut.oplog.Add(&v1.Operation{
			InstanceId: "test", RepoId: "local", RepoGuid: repoGUID, PlanId: "_system_",
			FlowId: int64(idx + 1), Status: v1.OperationStatus_STATUS_SUCCESS,
			UnixTimeStartMs: start, UnixTimeEndMs: start + 1000,
			Op: &v1.Operation_OperationForget{OperationForget: &v1.OperationForget{
				Policy: policy,
				Forget: []*v1.ResticSnapshot{
					{Id: snapshotID, UnixTimeMs: snapshotTime.UnixMilli(), Tags: []string{"plan:a", "created-by:test"}},
				},
			}},
		}); err != nil {
			t.Fatal(err)
		}
	}

	response, err := sut.handler.GetSummaryDashboard(context.Background(), connect.NewRequest(&emptypb.Empty{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, summary := range append(response.Msg.PlanSummaries, response.Msg.RepoSummaries...) {
		var removed int64
		for _, day := range summary.HistoryLast_30Days {
			removed += day.GetRetentionRemoved()
		}
		want := int64(1)
		if summary.Id == "b" {
			want = 0
		}
		if removed != want {
			t.Errorf("%s: retention removals = %d, want %d", summary.Id, removed, want)
		}
	}
}

func TestSummaryOverdueFlags(t *testing.T) {
	// Fixed UTC reference: "today" is Jun 30 2026; the window is the prior 9 days.
	day := func(n int) time.Time { return time.Date(2026, 6, 21, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n) }
	at := func(n int, hour int) time.Time { return day(n).Add(time.Duration(hour) * time.Hour) }
	now := at(9, 12) // noon on the last day

	tests := []struct {
		name                     string
		lastOkBackupBeforeWindow time.Time
		okBackupDates            []time.Time
		allowedGap               time.Duration
		expected                 []int // indices of days expected to be flagged overdue
	}{
		{
			name:          "no backups ever means no expectation",
			okBackupDates: nil,
			allowedGap:    24 * time.Hour,
			expected:      nil,
		},
		{
			name:          "daily cadence kept",
			okBackupDates: []time.Time{at(0, 1), at(1, 1), at(2, 1), at(3, 1), at(4, 1), at(5, 1), at(6, 1), at(7, 1), at(8, 1), at(9, 1)},
			allowedGap:    30 * time.Hour, // 24h * 1.25 grace
			expected:      nil,
		},
		{
			name:          "daily cadence with one skipped day",
			okBackupDates: []time.Time{at(0, 1), at(1, 1), at(2, 1), at(4, 1), at(5, 1), at(6, 1), at(7, 1), at(8, 1), at(9, 1)},
			allowedGap:    30 * time.Hour,
			// At day3's close the day2 01:00 backup is 47h old; day4 recovers with a
			// backup of its own (and renders as backed-up, not overdue).
			expected: []int{3},
		},
		{
			name:          "weekly cadence never overdue within window",
			okBackupDates: []time.Time{at(1, 2), at(8, 2)},
			allowedGap:    8 * 24 * time.Hour,
			expected:      nil,
		},
		{
			name:          "stalled plan flags tail days",
			okBackupDates: []time.Time{at(0, 1), at(1, 1)},
			allowedGap:    30 * time.Hour,
			// At day2's close the day1 01:00 backup is 47h old, and it only ages from there.
			expected: []int{2, 3, 4, 5, 6, 7, 8, 9},
		},
		{
			name:                     "pre-window staleness resolved in window stays muted",
			lastOkBackupBeforeWindow: day(-5),
			okBackupDates:            []time.Time{at(3, 1), at(5, 1), at(7, 1), at(9, 1)},
			allowedGap:               48 * time.Hour,
			// The stale day(-5) anchor is ignored because the window has its own good
			// backups: the overdue stretch ended before day3 and is resolved history.
			expected: nil,
		},
		{
			name:                     "fully stalled plan flags every day",
			lastOkBackupBeforeWindow: day(-5),
			okBackupDates:            nil,
			allowedGap:               48 * time.Hour,
			// No good backup in the window: the anchor drives staleness, and every
			// day closes more than 48h past it.
			expected: []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9},
		},
		{
			name:          "sub-daily schedule with a backup each day is never overdue",
			okBackupDates: []time.Time{at(0, 2), at(1, 2), at(2, 2), at(3, 2), at(4, 2), at(5, 2), at(6, 2), at(7, 2), at(8, 2), at(9, 2)},
			allowedGap:    75 * time.Minute, // hourly cadence * 1.25 grace
			// Every day has an OK backup at 02:00. Its close (midnight) is ~22h past
			// that, far beyond the gap, but a day that backed up is never overdue.
			expected: nil,
		},
		{
			name:          "sub-daily schedule flags a fully missed day",
			okBackupDates: []time.Time{at(0, 2), at(1, 2), at(3, 2), at(4, 2), at(5, 2), at(6, 2), at(7, 2), at(8, 2), at(9, 2)}, // day2 missing
			allowedGap:    75 * time.Minute,
			// Day 2 has no OK backup of its own and closes far past the allowed gap;
			// day 3 recovers with its own backup and stays backed-up.
			expected: []int{2},
		},
		{
			name:          "gap exactly at allowed staleness is not overdue",
			okBackupDates: []time.Time{at(0, 0), at(2, 0), at(4, 0), at(6, 0), at(8, 0)},
			allowedGap:    48 * time.Hour,
			// Every day's close lands at most exactly on a deadline, never past one.
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			acc := newSummaryAcc(day(0))
			acc.reachedCutoff = true // span the full window from day 0
			acc.okBackupDates = tt.okBackupDates
			acc.lastOkBackupBeforeWindow = tt.lastOkBackupBeforeWindow

			history := acc.finalize("test", now, tt.allowedGap).HistoryLast_30Days
			if len(history) != 10 {
				t.Fatalf("expected 10 day buckets, got %d", len(history))
			}
			expectedSet := make(map[int]bool)
			for _, i := range tt.expected {
				expectedSet[i] = true
			}
			for i, bucket := range history {
				if bucket.Overdue != expectedSet[i] {
					t.Errorf("day %d: overdue = %v, want %v", i, bucket.Overdue, expectedSet[i])
				}
			}
		})
	}
}
