//go:build unit

package service

import (
	"context"
	"errors"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestGroupQualityPolicyDefaultsToLegacy(t *testing.T) {
	for _, tc := range []struct {
		value string
		err   error
		want  bool
	}{{"", ErrSettingNotFound, false}, {"", errors.New("offline"), false}, {"true", nil, true}, {"false", nil, false}, {"invalid", nil, false}} {
		svc := NewSettingService(&multiGroupSettingRepo{value: tc.value, err: tc.err}, nil)
		require.Equal(t, tc.want, svc.APIKeyGroupQualityRoutingEnabled(context.Background()))
	}
}
