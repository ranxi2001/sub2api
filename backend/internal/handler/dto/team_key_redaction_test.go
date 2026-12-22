package dto

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestTeamKeyMapperRedactsStoredCredential(t *testing.T) {
	team := int64(1)
	for _, key := range []string{"tkh_stored_digest", "legacy-secret", ""} {
		require.Empty(t, APIKeyFromService(&service.APIKey{TeamID: &team, Key: key}).Key)
	}
	require.Equal(t, "tk_new_secret", APIKeyFromService(&service.APIKey{TeamID: &team, Key: "tk_new_secret"}).Key)
	require.Equal(t, "personal-key", APIKeyFromService(&service.APIKey{Key: "personal-key"}).Key)
}

func TestPelicanSelfKeyMarkerDoesNotRevealCredential(t *testing.T) {
	for _, key := range []string{"app:pelican:7:12", "app:oauth", "sk-app.example"} {
		k := &service.APIKey{UserID: 7, Name: "鹈鹕测智", Key: key}
		for _, out := range []*APIKey{APIKeyFromService(k), &APIKeyFromServiceAdmin(k).APIKey} {
			require.Empty(t, out.Key)
			require.Equal(t, key == "app:pelican:7:12", out.PelicanSelfTest)
		}
	}
}
