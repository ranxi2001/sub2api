package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const qqGraphURL = "https://graph.qq.com"

var defaultQQOAuthHTTPClient = &http.Client{
	Timeout: 10 * time.Second,
	// Tencent's GET requests carry credentials in the query string.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type qqOAuthClient struct {
	config     config.QQConnectConfig
	httpClient *http.Client
}

type qqAPIResponse struct {
	Error            json.Number `json:"error"`
	ErrorDescription string      `json:"error_description"`
}

func (r qqAPIResponse) err() error {
	if r.Error != "" && r.Error != "0" {
		return fmt.Errorf("QQ Connect error %s: %s", r.Error, r.ErrorDescription)
	}
	return nil
}

type qqUserInfo struct {
	qqAPIResponse
	Ret         *int   `json:"ret"`
	Message     string `json:"msg"`
	Nickname    string `json:"nickname"`
	AvatarLarge string `json:"figureurl_qq_2"`
	AvatarSmall string `json:"figureurl_qq_1"`
}

func buildQQAuthorizeURL(cfg config.QQConnectConfig, state string) string {
	query := url.Values{
		"response_type": {"code"},
		"client_id":     {cfg.AppID},
		"redirect_uri":  {cfg.RedirectURL},
		"state":         {state},
		"scope":         {"get_user_info"},
	}
	return qqGraphURL + "/oauth2.0/authorize?" + query.Encode()
}

func (c qqOAuthClient) exchangeCode(ctx context.Context, code string) (string, error) {
	body, err := c.get(ctx, "/oauth2.0/token", url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {c.config.AppID},
		"client_secret": {c.config.AppKey},
		"code":          {code},
		"redirect_uri":  {c.config.RedirectURL},
		"fmt":           {"json"},
	})
	if err != nil {
		return "", err
	}
	var response struct {
		qqAPIResponse
		AccessToken string `json:"access_token"`
	}
	form, err := decodeQQResponse(body, &response, true)
	if err != nil {
		return "", err
	}
	if form != nil {
		response.AccessToken = form.Get("access_token")
	}
	if err := response.err(); err != nil {
		return "", err
	}
	if strings.TrimSpace(response.AccessToken) == "" {
		return "", fmt.Errorf("QQ Connect response is missing access_token")
	}
	return response.AccessToken, nil
}

func (c qqOAuthClient) getOpenID(ctx context.Context, accessToken string) (string, error) {
	body, err := c.get(ctx, "/oauth2.0/me", url.Values{"access_token": {accessToken}, "fmt": {"json"}})
	if err != nil {
		return "", err
	}
	var response struct {
		qqAPIResponse
		ClientID json.RawMessage `json:"client_id"`
		OpenID   string          `json:"openid"`
	}
	if _, err := decodeQQResponse(body, &response, false); err != nil {
		return "", err
	}
	if err := response.err(); err != nil {
		return "", err
	}
	if len(response.ClientID) != 0 {
		var clientID string
		if err := json.Unmarshal(response.ClientID, &clientID); err != nil {
			var numericID json.Number
			if err := json.Unmarshal(response.ClientID, &numericID); err == nil {
				clientID = numericID.String()
			}
		}
		if clientID != c.config.AppID {
			return "", fmt.Errorf("QQ Connect response client_id does not match the configured app ID")
		}
	}
	openID := strings.TrimSpace(response.OpenID)
	if openID == "" {
		return "", fmt.Errorf("QQ Connect response is missing openid")
	}
	return openID, nil
}

func (c qqOAuthClient) getUserInfo(ctx context.Context, accessToken, openID string) (qqUserInfo, error) {
	body, err := c.get(ctx, "/user/get_user_info", url.Values{
		"access_token":       {accessToken},
		"oauth_consumer_key": {c.config.AppID},
		"openid":             {openID},
	})
	if err != nil {
		return qqUserInfo{}, err
	}
	var info qqUserInfo
	if _, err := decodeQQResponse(body, &info, false); err != nil {
		return qqUserInfo{}, err
	}
	if err := info.err(); err != nil {
		return qqUserInfo{}, err
	}
	if info.Ret == nil {
		return qqUserInfo{}, fmt.Errorf("QQ Connect user info is missing ret")
	}
	if *info.Ret != 0 {
		return qqUserInfo{}, fmt.Errorf("QQ Connect user info error %d: %s", *info.Ret, info.Message)
	}
	return info, nil
}

func (c qqOAuthClient) get(ctx context.Context, path string, query url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, qqGraphURL+path+"?"+query.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("could not create QQ Connect request for %s", path)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("QQ Connect request failed for %s", path)
	}
	defer func() { _ = resp.Body.Close() }()
	const maxQQResponseBytes = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxQQResponseBytes+1))
	if err != nil || len(body) > maxQQResponseBytes {
		return nil, fmt.Errorf("could not read QQ Connect response for %s", path)
	}
	if resp.StatusCode != http.StatusOK {
		var upstream qqAPIResponse
		if _, err := decodeQQResponse(body, &upstream, false); err != nil {
			return nil, fmt.Errorf("QQ Connect returned HTTP %d for %s: %w", resp.StatusCode, path, err)
		}
		if err := upstream.err(); err != nil {
			return nil, fmt.Errorf("QQ Connect returned HTTP %d for %s: %w", resp.StatusCode, path, err)
		}
		return nil, fmt.Errorf("QQ Connect returned HTTP %d for %s", resp.StatusCode, path)
	}
	return body, nil
}

// QQ uses callback(...) for legacy responses and can return form-encoded errors.
func decodeQQResponse(body []byte, dst any, allowTokenForm bool) (url.Values, error) {
	body = bytes.TrimSpace(body)
	if payload, ok := bytes.CutPrefix(body, []byte("callback")); ok {
		payload = bytes.TrimSpace(payload)
		payload = bytes.TrimSpace(bytes.TrimSuffix(payload, []byte(";")))
		if len(payload) < 2 || payload[0] != '(' || payload[len(payload)-1] != ')' {
			return nil, fmt.Errorf("invalid QQ Connect JSONP response")
		}
		body = bytes.TrimSpace(payload[1 : len(payload)-1])
		if !bytes.HasPrefix(body, []byte("{")) {
			return nil, fmt.Errorf("invalid QQ Connect JSONP response")
		}
	}
	if bytes.HasPrefix(body, []byte("{")) {
		if err := json.Unmarshal(body, dst); err != nil {
			return nil, fmt.Errorf("invalid QQ Connect JSON response")
		}
		return nil, nil
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, fmt.Errorf("invalid QQ Connect form response")
	}
	if code := form.Get("error"); code != "" && code != "0" {
		return nil, fmt.Errorf("QQ Connect error %s: %s", code, form.Get("error_description"))
	}
	if allowTokenForm && len(form["access_token"]) == 1 {
		return form, nil
	}
	return nil, fmt.Errorf("unrecognized QQ Connect response")
}
