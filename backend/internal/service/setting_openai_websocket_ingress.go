package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	openAIWebSocketIngressDBTimeout = 5 * time.Second
	openAIWebSocketIngressCacheTTL  = 60 * time.Second
)

type cachedOpenAIWebSocketIngressMode struct {
	mode      string
	expiresAt time.Time
}

func validOpenAIWebSocketIngressMode(mode string) bool {
	switch mode {
	case OpenAIWebSocketIngressModeAuto, OpenAIWebSocketIngressModeEnabled, OpenAIWebSocketIngressModeDisabled:
		return true
	default:
		return false
	}
}

func (s *SettingService) GetOpenAIWebSocketIngressMode(ctx context.Context) (string, error) {
	if s == nil || s.settingRepo == nil {
		return OpenAIWebSocketIngressModeAuto, nil
	}
	mode, err := s.settingRepo.GetValue(ctx, SettingKeyOpenAIWebSocketIngressMode)
	if err == nil {
		mode = strings.ToLower(strings.TrimSpace(mode))
		if mode == "" {
			return s.getOpenAIWebSocketIngressLegacyMode(ctx)
		}
		if !validOpenAIWebSocketIngressMode(mode) {
			return "", fmt.Errorf("invalid OpenAI WebSocket ingress mode %q", mode)
		}
		return mode, nil
	}
	if !errors.Is(err, ErrSettingNotFound) {
		return "", fmt.Errorf("get OpenAI WebSocket ingress mode: %w", err)
	}
	return s.getOpenAIWebSocketIngressLegacyMode(ctx)
}

func (s *SettingService) getOpenAIWebSocketIngressLegacyMode(ctx context.Context) (string, error) {
	value, err := s.settingRepo.GetValue(ctx, SettingKeyOpenAIWebSocketIngressEnabled)
	if err != nil {
		if errors.Is(err, ErrSettingNotFound) {
			return OpenAIWebSocketIngressModeAuto, nil
		}
		return "", fmt.Errorf("get legacy OpenAI WebSocket ingress setting: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return OpenAIWebSocketIngressModeAuto, nil
	case "true":
		return OpenAIWebSocketIngressModeEnabled, nil
	case "false":
		return OpenAIWebSocketIngressModeDisabled, nil
	default:
		return "", fmt.Errorf("invalid legacy OpenAI WebSocket ingress setting %q", value)
	}
}

func (s *SettingService) SetOpenAIWebSocketIngressMode(ctx context.Context, mode string) error {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if !validOpenAIWebSocketIngressMode(mode) {
		return fmt.Errorf("mode must be auto, enabled, or disabled")
	}
	if s == nil || s.settingRepo == nil {
		return fmt.Errorf("setting repository is unavailable")
	}
	s.openAIWebSocketIngressMu.Lock()
	defer s.openAIWebSocketIngressMu.Unlock()
	if err := s.settingRepo.Set(ctx, SettingKeyOpenAIWebSocketIngressMode, mode); err != nil {
		return err
	}
	s.storeOpenAIWebSocketIngressMode(mode)
	return nil
}

func (s *SettingService) ResolveOpenAIWebSocketIngressMode(ctx context.Context) string {
	if s == nil {
		return OpenAIWebSocketIngressModeAuto
	}
	if cached := s.openAIWebSocketIngressCache.Load(); cached != nil && time.Now().Before(cached.expiresAt) && validOpenAIWebSocketIngressMode(cached.mode) {
		return cached.mode
	}
	result, _, _ := s.openAIWebSocketIngressSF.Do("openai_websocket_ingress_mode", func() (any, error) {
		if cached := s.openAIWebSocketIngressCache.Load(); cached != nil && time.Now().Before(cached.expiresAt) && validOpenAIWebSocketIngressMode(cached.mode) {
			return cached.mode, nil
		}
		if ctx == nil {
			ctx = context.Background()
		}
		dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), openAIWebSocketIngressDBTimeout)
		defer cancel()
		mode, err := s.GetOpenAIWebSocketIngressMode(dbCtx)
		if err != nil {
			if cached := s.openAIWebSocketIngressCache.Load(); cached != nil && validOpenAIWebSocketIngressMode(cached.mode) {
				return cached.mode, nil
			}
			return OpenAIWebSocketIngressModeAuto, nil
		}
		s.storeOpenAIWebSocketIngressMode(mode)
		return mode, nil
	})
	if mode, ok := result.(string); ok && validOpenAIWebSocketIngressMode(mode) {
		return mode
	}
	return OpenAIWebSocketIngressModeAuto
}

func (s *SettingService) storeOpenAIWebSocketIngressMode(mode string) {
	value := mode
	s.openAIWebSocketIngressCache.Store(&cachedOpenAIWebSocketIngressMode{mode: value, expiresAt: time.Now().Add(openAIWebSocketIngressCacheTTL)})
}
