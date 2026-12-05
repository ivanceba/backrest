package tasks

import (
	"context"
	"testing"
	"time"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
	"github.com/garethgeorge/backrest/internal/logstore"
	"github.com/stretchr/testify/require"
)

func TestCollectGarbageKeepsRetentionEvidenceWithinDashboardWindow(t *testing.T) {
	r := &v1.Repo{Id: "local", Guid: "test-repo"}
	runner := setupTestRunner(t, newTestConfig(r), nil)
	logs, err := logstore.NewLogStore(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, logs.Close()) })

	now := time.Now()
	addForgottenFlow := func(id int64, daysAgo int) *v1.Operation {
		start := now.AddDate(0, 0, -daysAgo).UnixMilli()
		snapshot := &v1.ResticSnapshot{Id: testSnapshotID, UnixTimeMs: start}
		index := &v1.Operation{
			RepoId: r.Id, RepoGuid: r.Guid, PlanId: "plan", FlowId: id,
			UnixTimeStartMs: start, Status: v1.OperationStatus_STATUS_SUCCESS,
			Op: &v1.Operation_OperationIndexSnapshot{OperationIndexSnapshot: &v1.OperationIndexSnapshot{
				Forgot: true, Snapshot: snapshot,
			}},
		}
		forget := &v1.Operation{
			RepoId: r.Id, RepoGuid: r.Guid, PlanId: "plan", FlowId: id,
			UnixTimeStartMs: start + 1000, Status: v1.OperationStatus_STATUS_SUCCESS,
			Op: &v1.Operation_OperationForget{OperationForget: &v1.OperationForget{
				Forget: []*v1.ResticSnapshot{snapshot},
				Policy: &v1.RetentionPolicy{Policy: &v1.RetentionPolicy_PolicyKeepLastN{PolicyKeepLastN: 7}},
			}},
		}
		require.NoError(t, runner.CreateOperation(index, forget))
		return forget
	}
	recent := addForgottenFlow(1, 8)
	expired := addForgottenFlow(2, 31)

	require.NoError(t, NewCollectGarbageTask(logs).Run(context.Background(), ScheduledTask{}, runner))
	_, err = runner.GetOperation(recent.Id)
	require.NoError(t, err)
	_, err = runner.GetOperation(expired.Id)
	require.Error(t, err)
}
