package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/emailguard"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrEmailNotConfigured    = infraerrors.ServiceUnavailable("EMAIL_NOT_CONFIGURED", "email service not configured")
	ErrInvalidVerifyCode     = infraerrors.BadRequest("INVALID_VERIFY_CODE", "invalid or expired verification code")
	ErrVerifyCodeTooFrequent = infraerrors.TooManyRequests("VERIFY_CODE_TOO_FREQUENT", "please wait before requesting a new code")
	ErrVerifyCodeMaxAttempts = infraerrors.TooManyRequests("VERIFY_CODE_MAX_ATTEMPTS", "too many failed attempts, please request a new code")

	// Password reset errors
	ErrInvalidResetToken = infraerrors.BadRequest("INVALID_RESET_TOKEN", "invalid or expired password reset token")
)

// EmailCodeLimiter is shared by all verification flows on the same cache.
type EmailCodeLimiter interface {
	EmailCodeCooldown(context.Context, emailguard.Origin) time.Duration
	ReserveEmailCode(ctx context.Context, policy emailguard.Policy, origin emailguard.Origin) emailguard.Decision
}

// NotifyCodeWrite groups the existing account quota and code TTLs. The
// returned cleanup cancels only this exact write on delivery failure.
type NotifyCodeWrite struct {
	UserID                int64
	Email                 string
	Data                  VerificationCodeData
	TTL, Cooldown, Window time.Duration
	Limit                 int64
}

type NotifyCodeStore interface {
	PrepareNotifyCode(context.Context, NotifyCodeWrite) (func(context.Context) error, error)
}

// EmailCache defines cache operations for email service
type EmailCache interface {
	EmailCodeLimiter
	NotifyCodeStore
	GetVerificationCode(ctx context.Context, email string) (*VerificationCodeData, error)
	SetVerificationCode(ctx context.Context, email string, data *VerificationCodeData, ttl time.Duration) error
	DeleteVerificationCode(ctx context.Context, email string) error
	// IncrVerificationCodeAttempts atomically increments the attempt counter of an
	// existing code and returns the new count. Returns an error if the code is missing.
	IncrVerificationCodeAttempts(ctx context.Context, email string) (int, error)

	// Notify email verification code methods
	GetNotifyVerifyCode(ctx context.Context, email string) (*VerificationCodeData, error)
	SetNotifyVerifyCode(ctx context.Context, email string, data *VerificationCodeData, ttl time.Duration) error
	DeleteNotifyVerifyCode(ctx context.Context, email string) error
	IncrNotifyVerifyCodeAttempts(ctx context.Context, email string) (int, error)

	// Password reset token methods
	GetPasswordResetToken(ctx context.Context, email string) (*PasswordResetTokenData, error)
	SetPasswordResetToken(ctx context.Context, email string, data *PasswordResetTokenData, ttl time.Duration) error
	DeletePasswordResetToken(ctx context.Context, email string) error
	// ConsumePasswordResetToken atomically compares the stored token hash with
	// tokenHash and deletes it on match. Only one concurrent caller can succeed.
	ConsumePasswordResetToken(ctx context.Context, email, tokenHash string) (bool, error)

	// Password reset email cooldown methods
	// Returns true if in cooldown period (email was sent recently)
	IsPasswordResetEmailInCooldown(ctx context.Context, email string) bool
	SetPasswordResetEmailCooldown(ctx context.Context, email string, ttl time.Duration) error

	// Notify code rate limiting per user
	IncrNotifyCodeUserRate(ctx context.Context, userID int64, window time.Duration) (int64, error)
	GetNotifyCodeUserRate(ctx context.Context, userID int64) (int64, error)
}

// VerificationCodeData represents verification code data
type VerificationCodeData struct {
	Code      string
	Attempts  int
	CreatedAt time.Time
	ExpiresAt time.Time // absolute expiry; used to preserve remaining TTL when updating attempts
}

// PasswordResetTokenData represents password reset token data
type PasswordResetTokenData struct {
	UserID    int64
	SubsiteID *int64
	// Token holds the hex-encoded SHA-256 hash of the reset token (never the plaintext).
	Token     string
	CreatedAt time.Time
}

const (
	verifyCodeTTL         = 15 * time.Minute
	verifyCodeCooldown    = 1 * time.Minute
	maxVerifyCodeAttempts = 5

	// Password reset token settings
	passwordResetTokenTTL = 30 * time.Minute

	// Password reset email cooldown (prevent email bombing)
	passwordResetEmailCooldown = 30 * time.Second
)

// SMTPConfig SMTP配置
type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	FromName string
	UseTLS   bool
}

// EmailService 邮件服务
type EmailService struct {
	sites                    SubsiteRepository
	settingRepo              SettingRepository
	cache                    EmailCache
	notificationEmailService *NotificationEmailService
	secretEncryptor          SecretEncryptor
	resendHTTPMu             sync.RWMutex
	resendHTTPTransport      http.RoundTripper
}

// NewEmailService 创建邮件服务实例
func NewEmailService(settingRepo SettingRepository, cache EmailCache) *EmailService {
	return &EmailService{
		settingRepo: settingRepo,
		cache:       cache,
	}
}

func (s *EmailService) SetSecretEncryptor(encryptor SecretEncryptor) {
	if s != nil {
		s.secretEncryptor = encryptor
	}
}

// SetResendHTTPTransport replaces the HTTP transport for isolated tests.
func (s *EmailService) SetResendHTTPTransport(transport http.RoundTripper) {
	if s == nil || transport == nil {
		return
	}
	s.resendHTTPMu.Lock()
	s.resendHTTPTransport = transport
	s.resendHTTPMu.Unlock()
}

func ProvideEmailService(settingRepo SettingRepository, cache EmailCache, encryptor SecretEncryptor, sites SubsiteRepository) *EmailService {
	s := NewEmailService(settingRepo, cache)
	s.sites = sites
	s.SetSecretEncryptor(encryptor)
	return s
}

// Resolve a customer message at delivery time. Never fall back to the main
// brand when a customer's site has been suspended or its domain revoked.
func (s *EmailService) emailContext(ctx context.Context, userID int64) (context.Context, error) {
	requested, _ := SubsiteTenantFromContext(ctx)
	if userID == 0 && requested == nil {
		return ctx, nil
	}
	if s.sites == nil {
		if requested != nil {
			return nil, ErrSubsiteUnavailable
		}
		return ctx, nil
	}
	site, err := s.sites.EmailSite(ctx, userID, requested)
	if err != nil {
		return nil, err
	}
	if site == nil {
		return ctx, nil
	}
	domain, err := NormalizeSubsiteDomain(site.MatchedDomain)
	if err != nil || domain != site.MatchedDomain || !site.IsActive() {
		return nil, ErrSubsiteUnavailable
	}
	return WithSubsiteTenant(ctx, site), nil
}

func (s *EmailService) SetNotificationEmailService(notificationEmailService *NotificationEmailService) {
	s.notificationEmailService = notificationEmailService
}

func firstEmailLocale(locales []string) string {
	if len(locales) == 0 {
		return ""
	}
	return strings.TrimSpace(locales[0])
}

func emailRecipientName(email string) string {
	trimmed := strings.TrimSpace(email)
	if trimmed == "" {
		return ""
	}
	if at := strings.Index(trimmed, "@"); at > 0 {
		return trimmed[:at]
	}
	return trimmed
}

// GetSMTPConfig 从数据库获取SMTP配置
func (s *EmailService) GetSMTPConfig(ctx context.Context) (*SMTPConfig, error) {
	keys := []string{
		SettingKeySMTPHost,
		SettingKeySMTPPort,
		SettingKeySMTPUsername,
		SettingKeySMTPPassword,
		SettingKeySMTPFrom,
		SettingKeySMTPFromName,
		SettingKeySMTPUseTLS,
	}

	settings, err := s.settingRepo.GetMultiple(ctx, keys)
	if err != nil {
		return nil, fmt.Errorf("get smtp settings: %w", err)
	}

	host := strings.TrimSpace(settings[SettingKeySMTPHost])
	if host == "" {
		return nil, ErrEmailNotConfigured
	}

	port := 587 // 默认端口
	if portStr := settings[SettingKeySMTPPort]; portStr != "" {
		if p, err := strconv.Atoi(portStr); err == nil {
			port = p
		}
	}

	useTLS := settings[SettingKeySMTPUseTLS] == "true"

	return &SMTPConfig{
		Host:     host,
		Port:     port,
		Username: strings.TrimSpace(settings[SettingKeySMTPUsername]),
		Password: strings.TrimSpace(settings[SettingKeySMTPPassword]),
		From:     strings.TrimSpace(settings[SettingKeySMTPFrom]),
		FromName: strings.TrimSpace(settings[SettingKeySMTPFromName]),
		UseTLS:   useTLS,
	}, nil
}

type ResendConfig struct {
	APIKey   string
	From     string
	FromName string
}

func (s *EmailService) EncryptResendAPIKey(apiKey string) (string, error) {
	if s == nil || s.secretEncryptor == nil {
		return "", errors.New("resend API key encryption is unavailable")
	}
	return s.secretEncryptor.Encrypt(strings.TrimSpace(apiKey))
}

func (s *EmailService) GetResendConfig(ctx context.Context) (*ResendConfig, error) {
	if s == nil || s.settingRepo == nil {
		return nil, ErrEmailNotConfigured
	}
	settings, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyResendAPIKey, SettingKeySMTPFrom, SettingKeySMTPFromName})
	if err != nil {
		return nil, fmt.Errorf("get Resend settings: %w", err)
	}
	if settings[SettingKeyResendAPIKey] == "" || s.secretEncryptor == nil {
		return nil, ErrEmailNotConfigured
	}
	apiKey, err := s.secretEncryptor.Decrypt(settings[SettingKeyResendAPIKey])
	if err != nil || strings.TrimSpace(apiKey) == "" {
		return nil, errors.New("resend API key could not be read")
	}
	return &ResendConfig{APIKey: apiKey, From: strings.TrimSpace(settings[SettingKeySMTPFrom]), FromName: strings.TrimSpace(settings[SettingKeySMTPFromName])}, nil
}

// CheckConfigured checks the selected provider without sending a message.
// Callers must not require SMTP settings when Resend is selected.
func (s *EmailService) CheckConfigured(ctx context.Context) error {
	if s == nil || s.settingRepo == nil {
		return ErrEmailNotConfigured
	}
	settings, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyEmailProvider})
	if err != nil {
		return fmt.Errorf("get email provider: %w", err)
	}
	if normalizeEmailProvider(settings[SettingKeyEmailProvider]) == EmailProviderResend {
		config, err := s.GetResendConfig(ctx)
		if err != nil {
			return err
		}
		if config.From == "" {
			return ErrEmailNotConfigured
		}
		return nil
	}
	config, err := s.GetSMTPConfig(ctx)
	if err != nil {
		return err
	}
	if config.From == "" {
		return ErrEmailNotConfigured
	}
	return nil
}

// SendEmail 发送邮件（使用数据库中保存的配置）
func (s *EmailService) SendEmail(ctx context.Context, to, subject, body string) error {
	return s.SendEmailAlternative(ctx, to, subject, body, "")
}

// SendEmailAlternative preserves both bodies through the selected real provider.
func (s *EmailService) SendEmailAlternative(ctx context.Context, to, subject, body, plain string) error {
	if s == nil || s.settingRepo == nil {
		return ErrEmailNotConfigured
	}
	providerSettings, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyEmailProvider})
	if err != nil {
		return fmt.Errorf("get email provider: %w", err)
	}
	if normalizeEmailProvider(providerSettings[SettingKeyEmailProvider]) == EmailProviderResend {
		config, err := s.GetResendConfig(ctx)
		if err != nil {
			return err
		}
		if site, ok := SubsiteTenantFromContext(ctx); ok {
			config.FromName = site.SiteName
		}
		return s.sendEmailWithResendAlternative(ctx, config, to, subject, body, plain)
	}
	config, err := s.GetSMTPConfig(ctx)
	if err != nil {
		return err
	}
	if site, ok := SubsiteTenantFromContext(ctx); ok {
		config.FromName = site.SiteName
	}
	return s.sendEmailWithSMTPAlternative(config, to, subject, body, plain)
}

const (
	resendSendEmailEndpoint = "https://api.resend.com/emails"
	resendRequestTimeout    = 15 * time.Second
)

type resendSendEmailRequest struct {
	From    string   `json:"from"`
	To      []string `json:"to"`
	Subject string   `json:"subject"`
	HTML    string   `json:"html"`
	Text    string   `json:"text,omitempty"`
}

func (s *EmailService) SendEmailWithResendConfig(ctx context.Context, config *ResendConfig, to, subject, body string) error {
	return s.sendEmailWithResendAlternative(ctx, config, to, subject, body, "")
}

func (s *EmailService) sendEmailWithResendAlternative(ctx context.Context, config *ResendConfig, to, subject, body, plain string) error {
	if config == nil || strings.TrimSpace(config.APIKey) == "" {
		return ErrEmailNotConfigured
	}
	from, err := parseSMTPAddress(config.From, "from")
	if err != nil {
		return errors.New("invalid Resend sender address")
	}
	recipient, err := parseSMTPAddress(to, "recipient")
	if err != nil {
		return errors.New("invalid email recipient")
	}
	fromName := sanitizeEmailHeader(config.FromName)
	if fromName == "" {
		fromName = from.Name
	}
	fromHeader := (&mail.Address{Name: fromName, Address: from.Address}).String()
	payload, err := json.Marshal(resendSendEmailRequest{From: fromHeader, To: []string{recipient.Address}, Subject: sanitizeEmailHeader(subject), HTML: body, Text: plain})
	if err != nil {
		return errors.New("could not prepare Resend email")
	}
	requestCtx, cancel := context.WithTimeout(ctx, resendRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, resendSendEmailEndpoint, bytes.NewReader(payload))
	if err != nil {
		return errors.New("could not prepare Resend request")
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(config.APIKey))
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{
		Timeout: resendRequestTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if s != nil {
		s.resendHTTPMu.RLock()
		if s.resendHTTPTransport != nil {
			client.Transport = s.resendHTTPTransport
		}
		s.resendHTTPMu.RUnlock()
	}
	response, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
			return errors.New("resend request timed out")
		}
		return errors.New("resend request failed")
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64*1024))
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}
	switch {
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return errors.New("resend authentication or permission failed")
	case response.StatusCode == http.StatusTooManyRequests:
		return errors.New("resend rate limit exceeded")
	case response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUnprocessableEntity:
		return errors.New("resend rejected the email request")
	case response.StatusCode >= http.StatusInternalServerError:
		return errors.New("resend service is unavailable")
	default:
		return errors.New("resend request failed")
	}
}

const smtpDialTimeout = 10 * time.Second
const smtpIOTimeout = 20 * time.Second

// SendEmailWithConfig 使用指定配置发送邮件
func (s *EmailService) SendEmailWithConfig(config *SMTPConfig, to, subject, body string) error {
	return s.sendEmailWithSMTPAlternative(config, to, subject, body, "")
}

func (s *EmailService) sendEmailWithSMTPAlternative(config *SMTPConfig, to, subject, body, plain string) error {
	var message smtpMessage
	var err error
	if plain == "" {
		message, err = buildSMTPMessage(config, to, subject, body)
	} else {
		message, err = buildSMTPMessageAlternative(config, to, subject, body, plain)
	}
	if err != nil {
		return err
	}

	client, err := s.connectSMTP(config)
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()

	auth := smtp.PlainAuth("", config.Username, config.Password, config.Host)
	if err = client.Auth(auth); err != nil {
		return fmt.Errorf("smtp auth: %w", err)
	}
	if err = client.Mail(message.envelopeFrom); err != nil {
		return fmt.Errorf("smtp mail: %w", err)
	}
	if err = client.Rcpt(message.envelopeTo); err != nil {
		return fmt.Errorf("smtp rcpt: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err = w.Write(message.data); err != nil {
		return fmt.Errorf("write msg: %w", err)
	}
	if err = w.Close(); err != nil {
		return fmt.Errorf("close writer: %w", err)
	}
	// Email is sent successfully after w.Close(), ignore Quit errors
	// Some SMTP servers return non-standard responses on QUIT
	_ = client.Quit()
	return nil
}

// smtpTestRootCAs 仅供单元测试注入自签 CA，生产环境始终为 nil（走系统信任链）。
var smtpTestRootCAs *x509.CertPool

func smtpTLSConfig(host string) *tls.Config {
	return &tls.Config{
		ServerName: host,
		// 强制 TLS 1.2+，避免协议降级导致的弱加密风险。
		MinVersion: tls.VersionTLS12,
		RootCAs:    smtpTestRootCAs,
	}
}

// connectSMTP 按配置建立 SMTP 会话，发送与测试连接共用此路径，
// 保证"测试连接成功 ⇔ 实际发信可用"：
//   - UseTLS=true：先尝试隐式 TLS（465 语义）；若服务器以明文应答
//     （587/25 等提交端口的 STARTTLS 语义），自动改走"明文连接 + 强制 STARTTLS"。
//     两种方式都无法建立加密连接时报错，绝不明文继续。
//   - UseTLS=false：明文连接后若服务器支持 STARTTLS 则机会式升级，
//     与 smtp.SendMail 的默认行为一致。
func (s *EmailService) connectSMTP(config *SMTPConfig) (*smtp.Client, error) {
	addr := fmt.Sprintf("%s:%d", config.Host, config.Port)
	dialer := &net.Dialer{Timeout: smtpDialTimeout}
	tlsConfig := smtpTLSConfig(config.Host)

	if config.UseTLS {
		conn, err := tls.DialWithDialer(dialer, "tcp", addr, tlsConfig)
		if err == nil {
			return newSMTPClient(conn, config.Host)
		}
		var recordErr tls.RecordHeaderError
		if !errors.As(err, &recordErr) {
			return nil, fmt.Errorf("tls dial: %w", err)
		}
		// SMTP 服务器先发问候语：明文问候会让 TLS 握手立刻返回
		// RecordHeaderError，据此可靠判定对端期望 STARTTLS。
		return s.connectSMTPStartTLS(dialer, addr, config.Host, tlsConfig, true)
	}

	return s.connectSMTPStartTLS(dialer, addr, config.Host, tlsConfig, false)
}

// connectSMTPStartTLS 建立明文连接并按需升级 STARTTLS。
// mandatory 为 true 时服务器必须支持 STARTTLS，否则报错。
func (s *EmailService) connectSMTPStartTLS(dialer *net.Dialer, addr, host string, tlsConfig *tls.Config, mandatory bool) (*smtp.Client, error) {
	conn, err := dialer.Dial("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("smtp dial: %w", err)
	}
	client, err := newSMTPClient(conn, host)
	if err != nil {
		return nil, err
	}
	if ok, _ := client.Extension("STARTTLS"); !ok {
		if mandatory {
			_ = client.Close()
			return nil, errors.New("smtp server does not support STARTTLS")
		}
		return client, nil
	}
	if err := client.StartTLS(tlsConfig); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("starttls: %w", err)
	}
	return client, nil
}

func newSMTPClient(conn net.Conn, host string) (*smtp.Client, error) {
	_ = conn.SetDeadline(time.Now().Add(smtpIOTimeout))
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("new smtp client: %w", err)
	}
	return client, nil
}

// GenerateVerifyCode 生成6位数字验证码
func (s *EmailService) GenerateVerifyCode() (string, error) {
	const digits = "0123456789"
	code := make([]byte, 6)
	for i := range code {
		num, err := rand.Int(rand.Reader, big.NewInt(int64(len(digits))))
		if err != nil {
			return "", err
		}
		code[i] = digits[num.Int64()]
	}
	return string(code), nil
}

// SendVerifyCode 发送验证码邮件
func (s *EmailService) SendVerifyCode(ctx context.Context, email, siteName string, locale ...string) error {
	_, err := s.sendVerifyCodeFor(ctx, emailRegistration, 0, email, siteName, firstEmailLocale(locale))
	return err
}

func (s *EmailService) sendVerifyCodeFor(ctx context.Context, purpose string, userID int64, email, siteName, locale string) (int, error) {
	decision, err := s.reserveEmailCode(ctx, purpose, userID, email, false)
	if err != nil {
		return 0, err
	}
	key := email
	if decision.Reason != "" && purpose == emailTOTP {
		key = totpVerificationKey(userID, email)
	}
	return decision.Countdown, s.sendReservedVerifyCode(ctx, email, key, siteName, locale)
}

func (s *EmailService) sendReservedVerifyCode(ctx context.Context, email, key, siteName, locale string) error {
	ctx, err := s.emailContext(ctx, 0)
	if err != nil {
		return err
	}
	if site, ok := SubsiteTenantFromContext(ctx); ok {
		siteName = site.SiteName
	}
	// 检查是否在冷却期内
	existing, err := s.cache.GetVerificationCode(ctx, key)
	if err == nil && existing != nil {
		if time.Since(existing.CreatedAt) < verifyCodeCooldown {
			return ErrVerifyCodeTooFrequent
		}
	}

	// 生成验证码
	code, err := s.GenerateVerifyCode()
	if err != nil {
		return fmt.Errorf("generate code: %w", err)
	}

	// 保存验证码到 Redis
	data := &VerificationCodeData{
		Code:      code,
		Attempts:  0,
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(verifyCodeTTL),
	}
	if err := s.cache.SetVerificationCode(ctx, key, data, verifyCodeTTL); err != nil {
		return fmt.Errorf("save verify code: %w", err)
	}

	if s.notificationEmailService != nil {
		err := s.notificationEmailService.Send(ctx, NotificationEmailSendInput{
			Event:          NotificationEmailEventAuthVerifyCode,
			Locale:         locale,
			RecipientEmail: email,
			RecipientName:  emailRecipientName(email),
			Variables: map[string]string{
				"verification_code":  code,
				"expires_in_minutes": strconv.Itoa(int(verifyCodeTTL / time.Minute)),
			},
		})
		if err == nil {
			return nil
		}
		if !shouldFallbackNotificationEmail(err) {
			return err
		}
		slog.Warn("failed to send templated verification email, falling back to legacy template")
	}

	// 构建邮件内容
	subject := fmt.Sprintf("[%s] Email Verification Code", siteName)
	body := s.buildVerifyCodeEmailBody(code, siteName)

	// 发送邮件
	if err := s.SendEmail(ctx, email, subject, body); err != nil {
		return fmt.Errorf("send email: %w", err)
	}

	return nil
}

// VerifyCode 验证验证码
func (s *EmailService) VerifyCode(ctx context.Context, email, code string) error {
	return verifyCodeWithAttempts(ctx, email, code,
		s.cache.GetVerificationCode, s.cache.IncrVerificationCodeAttempts,
		func() {
			if err := s.cache.DeleteVerificationCode(ctx, email); err != nil {
				slog.Error("failed to delete verification code after success")
			}
		})
}

// verifyCodeWithAttempts checks a verification code while enforcing the attempt cap
// atomically: each check first reserves an attempt via an atomic increment, so
// concurrent guesses can never evaluate more than maxVerifyCodeAttempts codes.
func verifyCodeWithAttempts(
	ctx context.Context, email, code string,
	get func(context.Context, string) (*VerificationCodeData, error),
	incr func(context.Context, string) (int, error),
	onSuccess func(),
) error {
	data, err := get(ctx, email)
	if err != nil || data == nil {
		return ErrInvalidVerifyCode
	}
	if data.Attempts >= maxVerifyCodeAttempts {
		return ErrVerifyCodeMaxAttempts
	}
	attempts, err := incr(ctx, email)
	if err != nil {
		return ErrInvalidVerifyCode
	}
	if attempts > maxVerifyCodeAttempts {
		return ErrVerifyCodeMaxAttempts
	}

	// constant-time comparison to prevent timing attacks
	if subtle.ConstantTimeCompare([]byte(data.Code), []byte(code)) != 1 {
		if attempts >= maxVerifyCodeAttempts {
			return ErrVerifyCodeMaxAttempts
		}
		return ErrInvalidVerifyCode
	}

	if onSuccess != nil {
		onSuccess()
	}
	return nil
}

// buildVerifyCodeEmailBody 构建验证码邮件HTML内容
func (s *EmailService) buildVerifyCodeEmailBody(code, siteName string) string {
	return fmt.Sprintf(`
<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
    <style>
        body { font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Oxygen, Ubuntu, sans-serif; background-color: #f5f5f5; margin: 0; padding: 20px; }
        .container { max-width: 600px; margin: 0 auto; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.1); }
        .header { background: linear-gradient(135deg, #667eea 0%%, #764ba2 100%%); color: white; padding: 30px; text-align: center; }
        .header h1 { margin: 0; font-size: 24px; }
        .content { padding: 40px 30px; text-align: center; }
        .code { font-size: 36px; font-weight: bold; letter-spacing: 8px; color: #333; background-color: #f8f9fa; padding: 20px 30px; border-radius: 8px; display: inline-block; margin: 20px 0; font-family: monospace; }
        .info { color: #666; font-size: 14px; line-height: 1.6; margin-top: 20px; }
        .footer { background-color: #f8f9fa; padding: 20px; text-align: center; color: #999; font-size: 12px; }
    </style>
</head>
<body>
    <div class="container">
        <div class="header">
            <h1>%s</h1>
        </div>
        <div class="content">
            <p style="font-size: 18px; color: #333;">Your verification code is:</p>
            <div class="code">%s</div>
            <div class="info">
                <p>This code will expire in <strong>15 minutes</strong>.</p>
                <p>If you did not request this code, please ignore this email.</p>
            </div>
        </div>
        <div class="footer">
            <p>This is an automated message, please do not reply.</p>
        </div>
    </div>
</body>
</html>
`, html.EscapeString(siteName), code)
}

// TestSMTPConnectionWithConfig 使用指定配置测试SMTP连接。
// 与 SendEmailWithConfig 共用 connectSMTP 建连（含 STARTTLS 升级逻辑），
// 避免出现"测试连接失败但实际发信成功"的不一致。
func (s *EmailService) TestSMTPConnectionWithConfig(config *SMTPConfig) error {
	client, err := s.connectSMTP(config)
	if err != nil {
		return fmt.Errorf("smtp connection failed: %w", err)
	}
	defer func() { _ = client.Close() }()

	auth := smtp.PlainAuth("", config.Username, config.Password, config.Host)
	if err := client.Auth(auth); err != nil {
		return fmt.Errorf("smtp authentication failed: %w", err)
	}

	// 认证成功即视为连接可用；与发送路径一致，忽略 QUIT 的非标准响应。
	_ = client.Quit()
	return nil
}

// GeneratePasswordResetToken generates a secure 32-byte random token (64 hex characters)
func (s *EmailService) GeneratePasswordResetToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// SendPasswordResetEmail sends a password reset email with a reset link
func (s *EmailService) SendPasswordResetEmail(ctx context.Context, email, siteName, resetURL string, locale ...string) error {
	if _, err := s.reserveEmailCode(ctx, emailRecovery, 0, email, false); err != nil {
		return err
	}
	return s.sendReservedPasswordReset(ctx, email, passwordResetDelivery{siteName: siteName, resetURL: resetURL}, firstEmailLocale(locale))
}

type passwordResetDelivery struct {
	userID    int64
	subsiteID *int64
	siteName  string
	resetURL  string
}

func (s *EmailService) sendReservedPasswordReset(ctx context.Context, email string, delivery passwordResetDelivery, locale string) error {
	ctx, err := s.emailContext(ctx, delivery.userID)
	if err != nil {
		return err
	}
	if delivery.userID > 0 && !int64PointerEqual(delivery.subsiteID, SubsiteIDFromContext(ctx)) {
		return ErrSubsiteForbidden
	}
	siteName, resetURL := delivery.siteName, delivery.resetURL
	if site, ok := SubsiteTenantFromContext(ctx); ok {
		siteName = site.SiteName
		resetURL = "https://" + site.MatchedDomain + "/reset-password"
	}
	// Only the SHA-256 hash of the token is stored, so an existing token cannot be
	// re-sent; always issue a fresh token (the email cooldown bounds resend frequency).
	token, err := s.GeneratePasswordResetToken()
	if err != nil {
		return fmt.Errorf("generate token: %w", err)
	}
	data := &PasswordResetTokenData{
		UserID:    delivery.userID,
		SubsiteID: SubsiteIDFromContext(ctx),
		Token:     hashPasswordResetToken(token),
		CreatedAt: time.Now(),
	}
	if err := s.cache.SetPasswordResetToken(ctx, email, data, passwordResetTokenTTL); err != nil {
		return fmt.Errorf("save reset token: %w", err)
	}

	// Build full reset URL with URL-encoded token and email
	fullResetURL := fmt.Sprintf("%s?email=%s&token=%s", resetURL, url.QueryEscape(email), url.QueryEscape(token))

	if s.notificationEmailService != nil {
		err := s.notificationEmailService.Send(ctx, NotificationEmailSendInput{
			Event:          NotificationEmailEventAuthPasswordReset,
			Locale:         locale,
			RecipientEmail: email,
			RecipientName:  emailRecipientName(email),
			Variables: map[string]string{
				"reset_url":          fullResetURL,
				"expires_in_minutes": strconv.Itoa(int(passwordResetTokenTTL / time.Minute)),
			},
		})
		if err == nil {
			return nil
		}
		if !shouldFallbackNotificationEmail(err) {
			return err
		}
		slog.Warn("failed to send templated password reset email, falling back to legacy template")
	}

	// Build email content
	subject := fmt.Sprintf("[%s] 密码重置请求", siteName)
	body := s.buildPasswordResetEmailBody(fullResetURL, siteName)

	// Send email
	if err := s.SendEmail(ctx, email, subject, body); err != nil {
		return fmt.Errorf("send email: %w", err)
	}

	return nil
}

// The queue has already reserved this send. Retain the original delivery cooldown.
func (s *EmailService) sendQueuedPasswordReset(ctx context.Context, email string, delivery passwordResetDelivery, locale string) error {
	// Check email cooldown to prevent email bombing
	if s.cache.IsPasswordResetEmailInCooldown(ctx, email) {
		slog.Info("password reset email skipped due to cooldown")
		return nil // Silent success to prevent revealing cooldown to attackers
	}

	// Send email using core method
	if err := s.sendReservedPasswordReset(ctx, email, delivery, locale); err != nil {
		return err
	}

	// Set cooldown marker (Redis TTL handles expiration)
	if err := s.cache.SetPasswordResetEmailCooldown(ctx, email, passwordResetEmailCooldown); err != nil {
		slog.Error("failed to set password reset cooldown")
	}

	return nil
}

// hashPasswordResetToken returns the hex-encoded SHA-256 of a reset token.
func hashPasswordResetToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// VerifyPasswordResetToken verifies the password reset token without consuming it
func (s *EmailService) VerifyPasswordResetToken(ctx context.Context, email, token string) error {
	_, err := s.verifiedResetToken(ctx, email, token)
	return err
}

func (s *EmailService) verifiedResetToken(ctx context.Context, email, token string) (*PasswordResetTokenData, error) {
	data, err := s.cache.GetPasswordResetToken(ctx, email)
	if err != nil || data == nil || token == "" || !int64PointerEqual(data.SubsiteID, SubsiteIDFromContext(ctx)) {
		return nil, ErrInvalidResetToken
	}
	if subtle.ConstantTimeCompare([]byte(data.Token), []byte(hashPasswordResetToken(token))) != 1 {
		return nil, ErrInvalidResetToken
	}
	return data, nil
}

// ConsumePasswordResetToken verifies and deletes the token atomically (one-time use).
func (s *EmailService) ConsumePasswordResetToken(ctx context.Context, email, token string) error {
	// Constant-time pre-check in Go; the atomic compare-and-delete below is authoritative.
	if err := s.VerifyPasswordResetToken(ctx, email, token); err != nil {
		return err
	}
	return s.consumeVerifiedResetToken(ctx, email, token)
}

func (s *EmailService) consumeVerifiedResetToken(ctx context.Context, email, token string) error {
	ok, err := s.cache.ConsumePasswordResetToken(ctx, email, hashPasswordResetToken(token))
	if err != nil {
		slog.Error("failed to consume password reset token")
		return ErrInvalidResetToken
	}
	if !ok {
		return ErrInvalidResetToken
	}
	return nil
}

// buildPasswordResetEmailBody builds the HTML content for password reset email
func (s *EmailService) buildPasswordResetEmailBody(resetURL, siteName string) string {
	return fmt.Sprintf(`
<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
    <style>
        body { font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Oxygen, Ubuntu, sans-serif; background-color: #f5f5f5; margin: 0; padding: 20px; }
        .container { max-width: 600px; margin: 0 auto; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.1); }
        .header { background: linear-gradient(135deg, #667eea 0%%, #764ba2 100%%); color: white; padding: 30px; text-align: center; }
        .header h1 { margin: 0; font-size: 24px; }
        .content { padding: 40px 30px; text-align: center; }
        .button { display: inline-block; background: linear-gradient(135deg, #667eea 0%%, #764ba2 100%%); color: white; padding: 14px 32px; text-decoration: none; border-radius: 8px; font-size: 16px; font-weight: 600; margin: 20px 0; }
        .button:hover { opacity: 0.9; }
        .info { color: #666; font-size: 14px; line-height: 1.6; margin-top: 20px; }
        .link-fallback { color: #666; font-size: 12px; word-break: break-all; margin-top: 20px; padding: 15px; background-color: #f8f9fa; border-radius: 4px; }
        .footer { background-color: #f8f9fa; padding: 20px; text-align: center; color: #999; font-size: 12px; }
        .warning { color: #e74c3c; font-weight: 500; }
    </style>
</head>
<body>
    <div class="container">
        <div class="header">
            <h1>%s</h1>
        </div>
        <div class="content">
            <p style="font-size: 18px; color: #333;">密码重置请求</p>
            <p style="color: #666;">您已请求重置密码。请点击下方按钮设置新密码：</p>
            <a href="%s" class="button">重置密码</a>
            <div class="info">
                <p>此链接将在 <strong>30 分钟</strong>后失效。</p>
                <p class="warning">如果您没有请求重置密码，请忽略此邮件。您的密码将保持不变。</p>
            </div>
            <div class="link-fallback">
                <p>如果按钮无法点击，请复制以下链接到浏览器中打开：</p>
                <p>%s</p>
            </div>
        </div>
        <div class="footer">
            <p>这是一封自动发送的邮件，请勿回复。</p>
        </div>
    </div>
</body>
</html>
`, html.EscapeString(siteName), html.EscapeString(resetURL), html.EscapeString(resetURL))
}
