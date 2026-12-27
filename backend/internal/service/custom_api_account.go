package service

import (
	"context"
	"slices"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// CustomAPIAccount is an account that offers custom interfaces.
type CustomAPIAccount struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Status  string   `json:"status"`
	BaseURL string   `json:"base_url"`
	APIs    []string `json:"apis"`
	// Only means that the account gets no ordinary requests.
	Only bool `json:"only"`
}

// SetCapabilities reads the capabilities as they are stored.
func (a *CustomAPIAccount) SetCapabilities(raw any) {
	account := Account{Credentials: map[string]any{openAIEndpointCapabilitiesCredentialKey: raw}}
	ordinary, custom, _ := account.splitCapabilities()
	a.APIs, a.Only = []string{}, len(ordinary) == 0
	for _, name := range custom {
		a.APIs = append(a.APIs, strings.TrimPrefix(name, customAPICapabilityPrefix))
	}
}

// splitCapabilities separates the custom interfaces from the rest. An account
// without a list serves the two ordinary ones.
func (a *Account) splitCapabilities() (ordinary, custom []string, listed bool) {
	configured, listed := a.openAIEndpointCapabilitySet()
	if !listed {
		return ordinaryCapabilities(), nil, false
	}
	for name, on := range configured {
		if !on {
			continue
		}
		if strings.HasPrefix(name, customAPICapabilityPrefix) {
			custom = append(custom, name)
		} else {
			ordinary = append(ordinary, name)
		}
	}
	slices.Sort(ordinary)
	slices.Sort(custom)
	return ordinary, custom, true
}

func ordinaryCapabilities() []string {
	return []string{string(OpenAIEndpointCapabilityChatCompletions), string(OpenAIEndpointCapabilityEmbeddings)}
}

// CustomAPIAccountChange switches an interface on or off for one account.
type CustomAPIAccountChange struct {
	API       string `json:"api"`
	AccountID int64  `json:"account_id"`
	Enabled   bool   `json:"enabled"`
	Only      bool   `json:"only"`
}

func (s *CustomUpstreamService) Accounts(ctx context.Context) ([]CustomAPIAccount, error) {
	return s.tasks.Accounts(ctx)
}

func (s *CustomUpstreamService) ChangeAccount(ctx context.Context, in CustomAPIAccountChange) (*CustomAPIAccount, error) {
	current, err := s.CustomAPIs(ctx)
	if err != nil {
		return nil, err
	}
	if in.Enabled && !slices.ContainsFunc(current.Items, func(api CustomAPI) bool { return api.ID == in.API }) {
		return nil, invalidCustomAPI(in.API, "Save this custom interface first.")
	}
	account, err := s.accounts.GetByID(ctx, in.AccountID)
	if err != nil {
		return nil, err
	}
	fail := func(kind, message string) (*CustomAPIAccount, error) {
		return nil, infraerrors.BadRequest("CUSTOM_API_ACCOUNT", message).WithMetadata(map[string]string{"kind": kind})
	}
	if account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey || account.AuthConnectionID != "" {
		return fail("type", "Custom interfaces need an OpenAI API key account.")
	}
	if in.Enabled && strings.TrimSpace(account.GetCredential("base_url")) == "" {
		return fail("base_url", "Enter the vendor's address as the base URL of this account first.")
	}
	name := string(CustomAPICapability(in.API))
	ordinary, custom, _ := account.splitCapabilities()
	custom = slices.DeleteFunc(custom, func(item string) bool { return item == name })
	if in.Enabled {
		custom = append(custom, name)
		if in.Only {
			ordinary = nil
		} else if len(ordinary) == 0 {
			ordinary = ordinaryCapabilities()
		}
	}
	names := slices.Concat(ordinary, custom)
	if len(names) == 0 {
		// An empty list means no limit, so the account would suddenly get
		// ordinary requests.
		return fail("last", "This account serves only this interface. Let it serve ordinary requests first, or pause it.")
	}
	credentials := shallowCopyMap(account.Credentials)
	if len(custom) == 0 && slices.Equal(names, ordinaryCapabilities()) {
		delete(credentials, openAIEndpointCapabilitiesCredentialKey)
	} else {
		stored := make([]any, len(names))
		for i, item := range names {
			stored[i] = item
		}
		credentials[openAIEndpointCapabilitiesCredentialKey] = stored
	}
	if err := persistAccountCredentials(ctx, s.accounts, account, credentials); err != nil {
		return nil, err
	}
	out := &CustomAPIAccount{ID: account.ID, Name: account.Name, Status: account.Status, BaseURL: account.GetCredential("base_url")}
	out.SetCapabilities(credentials[openAIEndpointCapabilitiesCredentialKey])
	return out, nil
}
