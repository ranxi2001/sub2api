package service

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"strings"
	"time"
)

// TeamInvitationDeliveryStore never receives the plaintext link.
type TeamInvitationDeliveryStore interface {
	InvitationHost(context.Context, int64) (string, error)
	FinishInvitationDelivery(context.Context, int64, string) error
}

type teamInviteJob struct {
	id                       int64
	address, token, frontend string
	store                    TeamInvitationDeliveryStore
}

type teamMailSender interface {
	SendEmailAlternative(context.Context, string, string, string, string) error
}

func invitationURL(frontend, host, token string) (string, error) {
	if host != "" {
		frontend = "https://" + host
	}
	u, err := url.Parse(strings.TrimSpace(frontend))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (host != "" && u.Host != host) {
		return "", ErrEmailNotConfigured
	}
	return u.JoinPath("teams", "invite", token).String(), nil
}

func (job *teamInviteJob) finish(status string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := job.store.FinishInvitationDelivery(ctx, job.id, status); err != nil {
		return "unknown"
	}
	return status
}

func (job *teamInviteJob) run(ctx context.Context, sender teamMailSender) {
	host, err := job.store.InvitationHost(ctx, job.id)
	if err != nil {
		job.finish("unavailable")
		return
	}
	link, err := invitationURL(job.frontend, host, job.token)
	if err != nil {
		job.finish("unavailable")
		return
	}
	// No user-supplied title, description, redirect or HTML.
	body := fmt.Sprintf(`<p>你收到了一份团队邀请。请使用受邀邮箱登录，核对团队信息后再决定是否加入。</p>
<p>You have a team invitation. Sign in with the invited address and review the team before joining.</p>
<p><a href="%s">查看邀请 · Review invitation</a></p>
<p>如不认识邀请人，可忽略此邮件。 If unexpected, ignore this email.</p>`, html.EscapeString(link))
	if err = sender.SendEmailAlternative(ctx, job.address, "团队邀请 · Team invitation", body, "查看邀请 · Review invitation\n"+link); err != nil {
		job.finish("failed")
		return
	}
	job.finish("submitted")
}

func (s *TeamService) enqueueInvitation(ctx context.Context, inv *TeamInvitation, token string) {
	store, ok := s.teamRepo.(TeamInvitationDeliveryStore)
	if !ok {
		inv.DeliveryStatus = "unavailable"
		return
	}
	job := &teamInviteJob{id: inv.ID, address: inv.InviteeEmail, token: token, store: store}
	if s.inviteQueue == nil || s.settingService == nil || s.inviteQueue.emailService.CheckConfigured(ctx) != nil {
		inv.DeliveryStatus = job.finish("unavailable")
		return
	}
	job.frontend = s.settingService.GetFrontendURL(ctx)
	select {
	case s.inviteQueue.taskChan <- EmailTask{TaskType: TaskTypeTeamInvitation, invitation: job}:
	default:
		inv.DeliveryStatus = job.finish("failed")
	}
}
