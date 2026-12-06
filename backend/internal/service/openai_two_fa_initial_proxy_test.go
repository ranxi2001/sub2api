package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type initialProxyLoginSettings struct {
	SettingRepository
	initial      OAuthAutoConfig
	fail         error
	reloginReads int
}

func (s *initialProxyLoginSettings) GetValue(_ context.Context, key string) (string, error) {
	if key == SettingKeyOAuthAutoConfig {
		if s.fail != nil {
			return "", s.fail
		}
		raw, err := json.Marshal(s.initial)
		return string(raw), err
	}
	s.reloginReads++
	return "", errors.New("unexpected remote login configuration read")
}

func TestTwoFAInitialProxyFailsBeforeRemoteLogin(t *testing.T) {
	cfg := DefaultOAuthAutoConfig()
	cfg.Enabled = true
	cfg.GroupIDs = []int64{17}
	cfg.AutoProxyEnabled = true
	cfg.StaticProxyIDs = []int64{29}
	for _, brokenSettings := range []bool{false, true} {
		t.Run(map[bool]string{false: "required_proxy", true: "settings_unavailable"}[brokenSettings], func(t *testing.T) {
			repo := &initialProxyLoginSettings{initial: cfg}
			if brokenSettings {
				repo.fail = errors.New("offline")
			}
			svc := NewOpenAIReloginService(repo)
			job, err := svc.StartTwoFALogin(context.Background(), OpenAIReloginCredentials{Email: "fixture@example.test", Password: "fixture", MFASecret: "fixture"})
			require.Error(t, err)
			require.Nil(t, job)
			require.Empty(t, svc.logins)
			require.Zero(t, repo.reloginReads, "must stop before constructing or dispatching a remote login")
		})
	}
}

func TestTwoFARemoteProxyPolicyCannotBeDisabledByInitialTemplate(t *testing.T) {
	for _, mode := range []string{"disabled_initial", "disabled_proxy", "other_platform"} {
		t.Run(mode, func(t *testing.T) {
			cfg := DefaultOAuthAutoConfig()
			cfg.Enabled = true
			cfg.GroupIDs = []int64{17}
			cfg.AutoProxyEnabled = true
			cfg.StaticProxyIDs = []int64{29}
			switch mode {
			case "disabled_initial":
				cfg.Enabled = false
			case "disabled_proxy":
				cfg.AutoProxyEnabled = false
			case "other_platform":
				cfg.Platform = PlatformGemini
			}
			repo := &initialProxyLoginSettings{initial: cfg}
			svc := NewOpenAIReloginService(repo)
			_, err := svc.StartTwoFALogin(context.Background(), OpenAIReloginCredentials{Email: "fixture@example.test", Password: "fixture", MFASecret: "fixture"})
			require.Error(t, err, "the deliberately missing relogin config stops this fixture")
			require.Zero(t, repo.reloginReads, "initial template settings cannot allow unproxied remote authorization")
		})
	}
}
