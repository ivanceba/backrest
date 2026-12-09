package protoutil

import v1 "github.com/garethgeorge/backrest/gen/go/v1"

// RetentionRemovedSnapshots returns evidence from successfully applied retention policies.
func RetentionRemovedSnapshots(op *v1.Operation) []*v1.ResticSnapshot {
	if op.GetStatus() != v1.OperationStatus_STATUS_SUCCESS {
		return nil
	}
	forget := op.GetOperationForget()
	if forget.GetPolicy().GetPolicy() == nil {
		return nil
	}
	return forget.GetForget()
}
