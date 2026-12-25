//go:build unit

package service

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"strconv"
	"testing"
	"time"
)

type agentInviteFixture struct {
	AffiliateRepository
	agentResellerRepository
	bound       bool
	rebateCalls int
}

func (f *agentInviteFixture) IsAgent(context.Context, int64) (bool, error) { return true, nil }
func (f *agentInviteFixture) EnsureUserAffiliate(_ context.Context, id int64) (*AffiliateSummary, error) {
	s := &AffiliateSummary{UserID: id, AffCode: "AGENTCODE", CreatedAt: time.Now()}
	if id == 11 && f.bound {
		owner := int64(9)
		s.InviterID = &owner
	}
	return s, nil
}
func (f *agentInviteFixture) GetAffiliateByCode(context.Context, string) (*AffiliateSummary, error) {
	return f.EnsureUserAffiliate(context.Background(), 9)
}
func (f *agentInviteFixture) BindInviter(_ context.Context, user, inviter int64) (bool, error) {
	f.bound = user == 11 && inviter == 9
	return f.bound, nil
}
func (f *agentInviteFixture) AccrueQuota(context.Context, int64, int64, float64, float64, int, *int64) (bool, error) {
	f.rebateCalls++
	return true, nil
}
func TestAgentAndRechargeSwitchesAreIndependent(t *testing.T) {
	for _, agent := range []bool{false, true} {
		for _, recharge := range []bool{false, true} {
			t.Run(strconv.FormatBool(agent)+"/"+strconv.FormatBool(recharge), func(t *testing.T) {
				repo := &agentInviteFixture{}
				settings := &bmRepoStub{getValueFn: func(_ context.Context, key string) (string, error) {
					switch key {
					case SettingKeyAgentResellerEnabled:
						return strconv.FormatBool(agent), nil
					case SettingKeyAffiliateEnabled:
						return strconv.FormatBool(recharge), nil
					case SettingKeyAffiliateRebateRate:
						return "20", nil
					default:
						return "0", nil
					}
				}}
				svc := NewAffiliateService(repo, NewSettingService(settings, &config.Config{}), nil, nil)
				require.NoError(t, svc.BindInviterByCode(context.Background(), 11, "AGENTCODE"))
				require.Equal(t, agent || recharge, repo.bound)
				amount, err := svc.AccrueInviteRebate(context.Background(), 11, 100)
				require.NoError(t, err)
				if recharge {
					require.Equal(t, 20.0, amount)
					require.Equal(t, 1, repo.rebateCalls)
				} else {
					require.Zero(t, amount)
					require.Zero(t, repo.rebateCalls)
				}
			})
		}
	}
}
