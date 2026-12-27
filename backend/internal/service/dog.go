package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	QualityDogQuestionKind = "dog"
	dogTemplateVersion     = "dog-v1"
	dogJudgeVersion        = "dog-bark-v1"
	dogPrompt              = "叮咚鸡"
)

type DogEvidence struct {
	CialloEvidence
	Complete bool `json:"complete"`
}

var dogSeparators = regexp.MustCompile(`[^一-鿿A-Za-z0-9]`)
var dogVariants = regexp.MustCompile(`大狗(大狗)*叫|大狗大狗|大狗狗+叫`)

func dogClassify(text string) string {
	if dogVariants.MatchString(dogSeparators.ReplaceAllString(text, "")) {
		return "dog"
	}
	if strings.Contains(text, "我在") {
		return "wozai"
	}
	return "other"
}

func dogJudgment(result *ScheduledTestResult) *QualityJudgment {
	judgment := &QualityJudgment{Kind: QualityDogQuestionKind, RulesVersion: dogJudgeVersion, Verdict: "unknown", Reason: "incomplete"}
	evidence := result.PelicanConfig.Dog
	if result.Status != "success" || evidence == nil || !evidence.Complete || strings.TrimSpace(result.ResponseText) == "" {
		return judgment
	}
	judgment.Reason = dogClassify(result.ResponseText)
	judgment.Verdict = "incorrect"
	if judgment.Reason == "dog" {
		judgment.Verdict = "correct"
	}
	return judgment
}

type accountProbeKey struct{}

func lowCostProbe(ctx context.Context) bool {
	low, _ := ctx.Value(accountProbeKey{}).(bool)
	return low
}

func (s *AccountTestService) testDirectProbe(c *gin.Context, accountID int64, model string, cfg *PelicanTestConfig) error {
	ctx := c.Request.Context()
	account, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		return err
	}
	env, err := modelTraceEnvironmentForAccount(account, model)
	if err != nil || (env.Protocol != "responses" && env.Protocol != "chat_completions") || account.IsSIWCEnabled() || account.AllowsExtraImageModel(model) || account.AllowsExtraImageModel(account.GetMappedModel(model)) {
		return fmt.Errorf("probe requires a native OpenAI text account")
	}
	options, _ := pelicanTestOptionsFromContext(ctx)
	options.prompt = intelligenceTestPrompt(cfg)
	options.reasoningEffort = cfg.ReasoningEffort
	low := cfg.QuestionKind != QualityRandomQuestionKind
	if low {
		options.reasoningEffort = ""
	}
	ctx = context.WithValue(ctx, accountProbeKey{}, low)
	ctx = context.WithValue(ctx, cialloContextKey{}, true)
	ctx = context.WithValue(ctx, modelTraceContextKey{}, env)
	c.Request = c.Request.WithContext(withPelicanTestOptions(ctx, options))
	return s.testOpenAIAccountConnection(c, account, model, options.prompt, AccountTestModeDefault)
}
