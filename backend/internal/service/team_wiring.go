package service

func ProvideTeamService(repo TeamRepository, billing *BillingCacheService, settings *SettingService, mail *EmailQueueService) *TeamService {
	teams := NewTeamService(repo, billing, nil, settings)
	teams.inviteQueue = mail
	return teams
}
func (s *APIKeyService) SetCollaboration(teams *TeamService, sites *SubsiteService) {
	s.teams = teams
	s.subsites = sites
	if teams != nil {
		teams.authCache = s
		teams.hooks = &teamHooks{repo: teams.teamRepo, keys: s}
		if teams.billingCache != nil {
			teams.billingCache.teamRepo, _ = teams.teamRepo.(TeamRuntimeRepository)
		}
	}
}
