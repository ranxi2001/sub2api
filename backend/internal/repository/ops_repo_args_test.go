//go:build unit

package repository

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpsReportMetadataStoresOnlyExplicitBoundaryEvidence(t *testing.T) {
	wire := 200
	encoded := opsReportMetadataJSON(&service.OpsInsertErrorLogInput{ClientStatusCode: &wire, StreamError: true, ErrorCode: "concurrency_limit", ErrorBody: "PRIVATE BODY", ErrorMessage: "PRIVATE PROMPT", UpstreamErrors: []*service.OpsUpstreamErrorEvent{{AccountName: "private@example.invalid"}}})
	var value map[string]any
	require.NoError(t, json.Unmarshal([]byte(encoded.(string)), &value))
	require.Equal(t, map[string]any{"wire_status": float64(200), "stream_error": true, "code": "concurrency_limit"}, value)
	require.Nil(t, opsReportMetadataJSON(&service.OpsInsertErrorLogInput{Stream: true, StatusCode: 502}), "legacy/inferred status is not explicit wire evidence")
}

func TestOpsInsertErrorLogArgsPreservesExplicitZeroUpstreamStatus(t *testing.T) {
	zero := 0
	args := opsInsertErrorLogArgs(&service.OpsInsertErrorLogInput{UpstreamStatusCode: &zero})

	require.Len(t, args, 40)
	encoded, ok := args[27].(sql.NullInt64)
	require.True(t, ok)
	require.True(t, encoded.Valid)
	require.Zero(t, encoded.Int64)
}

func TestOpsNullableIntPointerDistinguishesNilZeroAndStatus(t *testing.T) {
	missing := opsNullableIntPointer(nil).(sql.NullInt64)
	require.False(t, missing.Valid)

	zeroValue := 0
	zero := opsNullableIntPointer(&zeroValue).(sql.NullInt64)
	require.True(t, zero.Valid)
	require.Zero(t, zero.Int64)

	statusValue := 503
	status := opsNullableIntPointer(&statusValue).(sql.NullInt64)
	require.True(t, status.Valid)
	require.EqualValues(t, 503, status.Int64)
}
